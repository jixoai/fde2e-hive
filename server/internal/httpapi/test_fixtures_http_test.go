package httpapi_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jixoai/fde2e-hive/server/internal/httpapi"
	"github.com/jixoai/fde2e-hive/server/internal/mail"
	"github.com/jixoai/fde2e-hive/server/internal/session"
	"github.com/jixoai/fde2e-hive/server/internal/testfixture"
)

// fixtureEnabledConfig enables the test fixture harness with short timers.
func fixtureEnabledConfig(ttlMinutes int) func(*httpapi.Config) {
	return func(cfg *httpapi.Config) {
		cfg.TestFixtures = httpapi.TestFixturesConfig{
			Enabled:          true,
			TTLMinutes:       ttlMinutes,
			ReconcileTimeout: 10 * time.Second,
			ReconcilePoll:    50 * time.Millisecond,
		}
	}
}

// adminFixtureEnv logs an internal human admin in with a hive-audience session
// (the SSO-exchange equivalent) and returns the env.
func adminFixtureEnv(t *testing.T, pool *pgxpool.Pool, mutate func(*httpapi.Config)) (*testEnv, string, string) {
	t.Helper()
	suffix := randomSuffix(t)
	password := "fixture admin password 123"
	adminName := "fxadm" + suffix
	seedAdminAccount(t, pool, adminName, password)
	env := newTestEnv(t, pool, mutate)
	loginOK(t, env, adminName, password)
	return env, adminName, password
}

func fixtureScenarioJSON(t *testing.T, scene map[string]any) string {
	t.Helper()
	raw, err := json.Marshal(scene)
	if err != nil {
		t.Fatalf("marshal scenario: %v", err)
	}
	return string(raw)
}

// TestTestFixturesDisabledReturns404: with the default (disabled) config every
// fixture endpoint answers 404 E_NOT_FOUND for EVERY caller — anonymous,
// non-admin and real admin alike (the enabled guard runs before auth, so the
// closed surface is not an auth oracle) — and nothing is created.
func TestTestFixturesDisabledReturns404(t *testing.T) {
	pool := requireDatabase(t)
	env, adminName, password := adminFixtureEnv(t, pool, nil)
	scenario := fixtureScenarioJSON(t, map[string]any{
		"name":     "disabled",
		"accounts": []map[string]any{{"key": "a"}},
	})
	beforeRuns := countRows(t, pool, `SELECT count(*) FROM test_fixture_runs WHERE name = 'disabled'`)

	endpoints := []struct{ method, path string }{
		{http.MethodPost, "/api/admin/test-fixtures/runs"},
		{http.MethodGet, "/api/admin/test-fixtures/runs"},
		{http.MethodGet, "/api/admin/test-fixtures/runs/00000000-0000-4000-8000-000000000000"},
		{http.MethodDelete, "/api/admin/test-fixtures/runs/00000000-0000-4000-8000-000000000000"},
		{http.MethodPost, "/api/admin/test-fixtures/cleanup-expired"},
	}

	// Admin (hive session): 404 E_NOT_FOUND on every endpoint.
	for _, tc := range endpoints {
		bodyToSend := ""
		if tc.method == http.MethodPost && tc.path == "/api/admin/test-fixtures/runs" {
			bodyToSend = scenario
		}
		res := env.do(t, tc.method, tc.path, bodyToSend, nil)
		if res.status != http.StatusNotFound {
			t.Errorf("disabled admin %s %s status = %d, want 404 (body %s)", tc.method, tc.path, res.status, res.body)
		}
		if decode(t, res.body)["code"] != "E_NOT_FOUND" {
			t.Errorf("disabled admin %s %s code = %v, want E_NOT_FOUND", tc.method, tc.path, decode(t, res.body)["code"])
		}
	}

	// Anonymous: also 404 (not 401) — guard runs before auth.
	anonEnv := newTestEnv(t, pool, nil) // disabled harness
	for _, tc := range endpoints {
		bodyToSend := ""
		if tc.method == http.MethodPost && tc.path == "/api/admin/test-fixtures/runs" {
			bodyToSend = scenario
		}
		res := anonEnv.do(t, tc.method, tc.path, bodyToSend, nil)
		if res.status != http.StatusNotFound {
			t.Errorf("disabled anon %s %s status = %d, want 404 (body %s)", tc.method, tc.path, res.status, res.body)
		}
	}

	// Non-admin internal account (accounts cookie, no hive session): 404 as well.
	suffix := randomSuffix(t)
	userName := "fxdu" + suffix
	seedAccount(t, pool, accountSeed{Username: userName, Password: password})
	userEnv := newTestEnv(t, pool, nil)
	loginAccountsSession(t, userEnv, userName, password)
	if res := userEnv.do(t, http.MethodGet, "/api/admin/test-fixtures/runs", "", nil); res.status != http.StatusNotFound {
		t.Errorf("disabled non-admin list status = %d, want 404 (body %s)", res.status, res.body)
	}

	if after := countRows(t, pool, `SELECT count(*) FROM test_fixture_runs WHERE name = 'disabled'`); after != beforeRuns {
		t.Errorf("disabled fixture endpoint created runs: before=%d after=%d", beforeRuns, after)
	}
	_ = adminName
}

// TestTestFixturesAdminGates: anonymous 401; non-admin internal user 403;
// accounts-audience admin session 403; external account 403; self-service PAT
// 403; token-login session 403. None creates fixture data.
func TestTestFixturesAdminGates(t *testing.T) {
	pool := requireDatabase(t)
	suffix := randomSuffix(t)
	password := "fixture gate password 123"
	adminID := seedAdminAccount(t, pool, "fxga"+suffix, password)
	adminEnv := newTestEnv(t, pool, fixtureEnabledConfig(60))

	scenario := fixtureScenarioJSON(t, map[string]any{
		"name":     "gates",
		"accounts": []map[string]any{{"key": "a"}},
	})

	// Anonymous → 401.
	anonEnv := newTestEnv(t, pool, fixtureEnabledConfig(60))
	if res := anonEnv.do(t, http.MethodPost, "/api/admin/test-fixtures/runs", scenario, nil); res.status != http.StatusUnauthorized {
		t.Errorf("anonymous create status = %d, want 401", res.status)
	}
	if res := anonEnv.do(t, http.MethodGet, "/api/admin/test-fixtures/runs", "", nil); res.status != http.StatusUnauthorized {
		t.Errorf("anonymous list status = %d, want 401", res.status)
	}

	// Non-admin internal human → 403 (hive audience via loginOK promotion only
	// applies to admins; use the accounts login + SSO exchange for a hive
	// audience non-admin, which also tests the internal-human-admin gate).
	userName := "fxgu" + suffix
	seedAccount(t, pool, accountSeed{Username: userName, Password: password})
	userEnv := newTestEnv(t, pool, fixtureEnabledConfig(60))
	loginAccountsSession(t, userEnv, userName, password)
	// All internal accounts may enter hive (non-admin included); the admin-only
	// gate inside the fixture handlers must still refuse them with 403.
	exchangeHiveSession(t, userEnv, "/users")
	if res := userEnv.do(t, http.MethodPost, "/api/admin/test-fixtures/runs", scenario, nil); res.status != http.StatusForbidden {
		t.Errorf("non-admin hive session create status = %d, want 403 (body %s)", res.status, res.body)
	}

	// Accounts-audience admin session (no hive exchange) → 403.
	accountsAdminEnv := newTestEnv(t, pool, fixtureEnabledConfig(60))
	loginAccountsSession(t, accountsAdminEnv, "fxga"+suffix, password)
	if res := accountsAdminEnv.do(t, http.MethodPost, "/api/admin/test-fixtures/runs", scenario, nil); res.status != http.StatusForbidden {
		t.Errorf("accounts-audience admin create status = %d, want 403 (body %s)", res.status, res.body)
	}

	// External account → 403.
	extName := "fxge" + suffix
	seedAccount(t, pool, accountSeed{Username: extName, Password: password, Realm: "external"})
	extEnv := newTestEnv(t, pool, fixtureEnabledConfig(60))
	loginAccountsSession(t, extEnv, extName, password)
	if res := extEnv.do(t, http.MethodPost, "/api/admin/test-fixtures/runs", scenario, nil); res.status != http.StatusForbidden {
		t.Errorf("external account create status = %d, want 403 (body %s)", res.status, res.body)
	}

	// Self-service PAT of an internal admin → 403 (requireAdminConsole refuses).
	patRaw := "hive_pat_fxgate_" + suffix
	var patAccountID string
	if err := pool.QueryRow(context.Background(), `SELECT id::text FROM accounts WHERE username = $1`, "fxga"+suffix).Scan(&patAccountID); err != nil {
		t.Fatalf("load admin id: %v", err)
	}
	if _, err := pool.Exec(context.Background(), `
		INSERT INTO api_tokens (account_id, name, prefix, token_hash, scopes, issued_via)
		VALUES ($1::uuid, 'fx gate pat', $2, $3, ARRAY['account:read','tokens:read','tokens:write','mail:read']::text[], 'self_service')`,
		patAccountID, patRaw[:12], session.HashToken(patRaw)); err != nil {
		t.Fatalf("seed admin PAT: %v", err)
	}
	patEnv := newTestEnv(t, pool, fixtureEnabledConfig(60))
	if res := patEnv.do(t, http.MethodPost, "/api/admin/test-fixtures/runs", scenario, map[string]string{"Authorization": "Bearer " + patRaw}); res.status != http.StatusForbidden {
		t.Errorf("self-service PAT create status = %d, want 403 (body %s)", res.status, res.body)
	}

	// Admin token-login session (from an agent token) → 403.
	agentName := "fxgk" + suffix
	agentID := seedAccount(t, pool, accountSeed{Username: agentName, Password: password, ActorKind: "agent"})
	// Token-login requires an active internal agent account; the token-login
	// session holds the agent identity (never admin), so /api/admin/* is 403.
	agentToken := "hive_aglogin_" + suffix + strings.Repeat("x", 20)
	if _, err := pool.Exec(context.Background(), `
		INSERT INTO api_tokens (account_id, name, prefix, token_hash, scopes, issued_via)
		VALUES ($1::uuid, 'fx agent login', $2, $3, ARRAY['account:read']::text[], 'self_service')`,
		agentID, agentToken[:12], session.HashToken(agentToken)); err != nil {
		t.Fatalf("seed agent token: %v", err)
	}
	tokenEnv := newTestEnv(t, pool, fixtureEnabledConfig(60))
	exRes := tokenEnv.doAnon(t, http.MethodPost, "/api/auth/token/exchange", mustJSON(t, map[string]any{"token": agentToken}), nil)
	if exRes.status != http.StatusOK {
		t.Fatalf("token exchange setup status = %d, body %s", exRes.status, exRes.body)
	}
	// The Set-Cookie has the token-login session; install it on the jar.
	if cookieToken := sessionTokenFromSetCookie(t, exRes); cookieToken != "" {
		tokenEnv.client.Jar.SetCookies(serverURL(t, tokenEnv), []*http.Cookie{{Name: session.CookieName, Value: cookieToken, Path: "/"}})
	}
	if res := tokenEnv.do(t, http.MethodPost, "/api/admin/test-fixtures/runs", scenario, nil); res.status != http.StatusForbidden {
		t.Errorf("token-login session create status = %d, want 403 (body %s)", res.status, res.body)
	}
	// Admin env (real hive admin) is not used to create here; ensure nothing leaked.
	if n := countRows(t, pool, `SELECT count(*) FROM test_fixture_runs WHERE name = 'gates'`); n != 0 {
		t.Errorf("gate tests created %d fixture runs", n)
	}
	_, _ = adminEnv, adminID
}

// TestTestFixturesCreateListGetCleanupFlow covers the happy path: strict
// parse, 201 with handles + no-store, list/detail never leak secrets, cleanup
// returns counts and is idempotent, audits exist with actor.
func TestTestFixturesCreateListGetCleanupFlow(t *testing.T) {
	pool := requireDatabase(t)
	env, adminName, _ := adminFixtureEnv(t, pool, fixtureEnabledConfig(60))

	// Strict parse: unknown field → 400 E_VALIDATION.
	bad := env.do(t, http.MethodPost, "/api/admin/test-fixtures/runs", `{"name":"x","accuonts":[]}`, nil)
	if bad.status != http.StatusBadRequest {
		t.Fatalf("unknown-field scenario status = %d, want 400 (body %s)", bad.status, bad.body)
	}
	if decode(t, bad.body)["code"] != "E_VALIDATION" {
		t.Errorf("unknown-field code = %v, want E_VALIDATION", decode(t, bad.body)["code"])
	}

	scenario := fixtureScenarioJSON(t, map[string]any{
		"name":       "flow",
		"ttlMinutes": 30,
		"accounts": []map[string]any{
			{"key": "a", "capabilities": []string{"chat.basic", "mail.basic", "tokens:write"}},
			{"key": "b", "capabilities": []string{"chat.basic"}},
		},
		"steps": []map[string]any{
			{"op": "create_api_token", "account": "a", "label": "at", "scopes": []string{"account:read", "mail:read"}},
			{"op": "set_attribute", "account": "b", "attributeKey": "trade_password", "value": map[string]any{"v": 1}},
		},
	})
	create := env.do(t, http.MethodPost, "/api/admin/test-fixtures/runs", scenario, nil)
	if create.status != http.StatusCreated {
		t.Fatalf("create status = %d, want 201 (body %s)", create.status, create.body)
	}
	if create.header.Get("Cache-Control") != "no-store" {
		t.Errorf("create Cache-Control = %q, want no-store", create.header.Get("Cache-Control"))
	}
	created := decode(t, create.body)
	runObj, ok := created["run"].(map[string]any)
	if !ok {
		t.Fatalf("create body missing run: %s", create.body)
	}
	runID, _ := runObj["id"].(string)
	if runID == "" || runObj["state"] != "active" || runObj["autoCleanup"] != true {
		t.Fatalf("run object = %v", runObj)
	}
	cleanupRunsHTTP(t, pool, runID)
	handles, _ := created["handles"].(map[string]any)
	accounts, _ := handles["accounts"].(map[string]any)
	accA, _ := accounts["a"].(map[string]any)
	tokens, _ := handles["tokens"].(map[string]any)
	tokA, _ := tokens["at"].(map[string]any)
	password, _ := accA["password"].(string)
	plaintext, _ := tokA["plaintext"].(string)
	if password == "" || plaintext == "" {
		t.Fatalf("handles missing one-time secrets: %s", create.body)
	}

	// List: run appears, never contains the secrets.
	list := env.do(t, http.MethodGet, "/api/admin/test-fixtures/runs", "", nil)
	if list.status != http.StatusOK {
		t.Fatalf("list status = %d, body %s", list.status, list.body)
	}
	if list.header.Get("Cache-Control") != "no-store" {
		t.Errorf("list Cache-Control = %q, want no-store", list.header.Get("Cache-Control"))
	}
	if strings.Contains(string(list.body), password) || strings.Contains(string(list.body), plaintext) {
		t.Error("list response leaks a plaintext secret")
	}
	listBody := decode(t, list.body)
	items, _ := listBody["items"].([]any)
	if len(items) == 0 {
		t.Fatalf("list missing created run: %s", list.body)
	}
	found := false
	for _, raw := range items {
		item, _ := raw.(map[string]any)
		if item["id"] == runID {
			found = true
			if item["accountCount"].(float64) != 2 {
				t.Errorf("accountCount = %v, want 2", item["accountCount"])
			}
		}
	}
	if !found {
		t.Errorf("created run %s not in list", runID)
	}

	// Detail: accounts/tokens metadata present, never secrets.
	detail := env.do(t, http.MethodGet, "/api/admin/test-fixtures/runs/"+runID, "", nil)
	if detail.status != http.StatusOK {
		t.Fatalf("detail status = %d, body %s", detail.status, detail.body)
	}
	if detail.header.Get("Cache-Control") != "no-store" {
		t.Errorf("detail Cache-Control = %q, want no-store", detail.header.Get("Cache-Control"))
	}
	if strings.Contains(string(detail.body), password) || strings.Contains(string(detail.body), plaintext) {
		t.Error("detail response leaks a plaintext secret")
	}
	detailBody := decode(t, detail.body)
	detailTokens, _ := detailBody["tokens"].([]any)
	if len(detailTokens) != 1 {
		t.Errorf("detail tokens = %d, want 1", len(detailTokens))
	}
	detailAccounts, _ := detailBody["accounts"].([]any)
	if len(detailAccounts) != 2 {
		t.Errorf("detail accounts = %d, want 2", len(detailAccounts))
	}
	// 404 for unknown run.
	if res := env.do(t, http.MethodGet, "/api/admin/test-fixtures/runs/00000000-0000-4000-8000-000000000000", "", nil); res.status != http.StatusNotFound {
		t.Errorf("unknown run detail status = %d, want 404", res.status)
	}

	// Audit create with actor = admin.
	var createAuditActor string
	if err := pool.QueryRow(context.Background(), `
		SELECT actor_name FROM audit_events WHERE event_type = 'test_fixture.run.create' AND target_id = $1`, runID).Scan(&createAuditActor); err != nil {
		t.Fatalf("load create audit: %v", err)
	}
	if createAuditActor != adminName {
		t.Errorf("create audit actor = %q, want %q", createAuditActor, adminName)
	}

	// Cleanup: 200 with counts; summary audit with actor.
	del := env.do(t, http.MethodDelete, "/api/admin/test-fixtures/runs/"+runID, "", nil)
	if del.status != http.StatusOK {
		t.Fatalf("cleanup status = %d, body %s", del.status, del.body)
	}
	delBody := decode(t, del.body)
	if delBody["state"] != "cleaned" || delBody["accountsDeleted"].(float64) != 2 {
		t.Errorf("cleanup body = %v, want cleaned/2 accounts", delBody)
	}
	var cleanupActor string
	if err := pool.QueryRow(context.Background(), `
		SELECT actor_name FROM audit_events WHERE event_type = 'test_fixture.run.cleanup' AND target_id = $1`, runID).Scan(&cleanupActor); err != nil {
		t.Fatalf("load cleanup audit: %v", err)
	}
	if cleanupActor != adminName {
		t.Errorf("cleanup audit actor = %q, want %q", cleanupActor, adminName)
	}
	// Idempotent second delete → 200, zero counts.
	again := env.do(t, http.MethodDelete, "/api/admin/test-fixtures/runs/"+runID, "", nil)
	if again.status != http.StatusOK {
		t.Fatalf("second cleanup status = %d, body %s", again.status, again.body)
	}
	againBody := decode(t, again.body)
	if againBody["state"] != "cleaned" || againBody["accountsDeleted"].(float64) != 0 {
		t.Errorf("second cleanup body = %v, want cleaned/0", againBody)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM audit_events WHERE event_type = 'test_fixture.run.cleanup' AND target_id = $1`, runID); n != 1 {
		t.Errorf("cleanup summary audits = %d, want 1", n)
	}
	// Seeded admin still exists (real accounts untouched).
	if n := countRows(t, pool, `SELECT count(*) FROM accounts WHERE username = $1`, adminName); n != 1 {
		t.Errorf("admin account affected by cleanup")
	}
}

// TestTestFixturesCleanupExpiredEndpoint: manual sweep cleans only expired
// auto-cleanup runs.
func TestTestFixturesCleanupExpiredEndpoint(t *testing.T) {
	pool := requireDatabase(t)
	env, _, _ := adminFixtureEnv(t, pool, fixtureEnabledConfig(60))
	scenario := fixtureScenarioJSON(t, map[string]any{
		"name":     "sweep-http",
		"accounts": []map[string]any{{"key": "a"}},
	})
	create := env.do(t, http.MethodPost, "/api/admin/test-fixtures/runs", scenario, nil)
	if create.status != http.StatusCreated {
		t.Fatalf("create status = %d, body %s", create.status, create.body)
	}
	runID := decode(t, create.body)["run"].(map[string]any)["id"].(string)
	cleanupRunsHTTP(t, pool, runID)
	// Force the run expired.
	if _, err := pool.Exec(context.Background(), `UPDATE test_fixture_runs SET expires_at = now() - interval '1 minute' WHERE id = $1::uuid`, runID); err != nil {
		t.Fatalf("expire run: %v", err)
	}
	sweep := env.do(t, http.MethodPost, "/api/admin/test-fixtures/cleanup-expired", "", nil)
	if sweep.status != http.StatusOK {
		t.Fatalf("cleanup-expired status = %d, body %s", sweep.status, sweep.body)
	}
	body := decode(t, sweep.body)
	if body["cleaned"].(float64) < 1 {
		t.Errorf("cleanup-expired cleaned = %v, want >= 1", body["cleaned"])
	}
	if n := countRows(t, pool, `SELECT count(*) FROM test_fixture_runs WHERE id = $1::uuid AND state = 'cleaned'`, runID); n != 1 {
		t.Errorf("expired run not marked cleaned")
	}
}

// cleanupRunsHTTP deletes fixture runs created in a test even when the test
// assertion fails early (best effort; normal tests clean through the API).
func cleanupRunsHTTP(t *testing.T, pool *pgxpool.Pool, runID string) {
	t.Helper()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		var accountIDs []string
		rows, err := pool.Query(ctx, `SELECT account_id::text FROM test_fixture_accounts WHERE run_id = $1::uuid`, runID)
		if err == nil {
			for rows.Next() {
				var id string
				if rows.Scan(&id) == nil {
					accountIDs = append(accountIDs, id)
				}
			}
			rows.Close()
		}
		if len(accountIDs) > 0 {
			_, _ = pool.Exec(ctx, `DELETE FROM audit_events WHERE account_id = ANY($1::uuid[])`, accountIDs)
			_, _ = pool.Exec(ctx, `DELETE FROM mail_jobs WHERE mailbox_id IN (SELECT id FROM mailboxes WHERE owner_account_id = ANY($1::uuid[]))`, accountIDs)
			_, _ = pool.Exec(ctx, `DELETE FROM mailboxes WHERE owner_account_id = ANY($1::uuid[])`, accountIDs)
			_, _ = pool.Exec(ctx, `DELETE FROM accounts WHERE id = ANY($1::uuid[])`, accountIDs)
		}
		_, _ = pool.Exec(ctx, `DELETE FROM audit_events WHERE target_id = $1`, runID)
		_, _ = pool.Exec(ctx, `DELETE FROM test_fixture_runs WHERE id = $1::uuid`, runID)
	})
}

// TestTestFixturesConcurrentCleanupHTTP: parallel DELETE calls settle with one
// deleter, zero errors, one summary audit.
func TestTestFixturesConcurrentCleanupHTTP(t *testing.T) {
	pool := requireDatabase(t)
	env, _, _ := adminFixtureEnv(t, pool, fixtureEnabledConfig(60))
	scenario := fixtureScenarioJSON(t, map[string]any{
		"name":     "concurrent-http",
		"accounts": []map[string]any{{"key": "a"}, {"key": "b"}},
	})
	create := env.do(t, http.MethodPost, "/api/admin/test-fixtures/runs", scenario, nil)
	if create.status != http.StatusCreated {
		t.Fatalf("create status = %d, body %s", create.status, create.body)
	}
	runID := decode(t, create.body)["run"].(map[string]any)["id"].(string)
	cleanupRunsHTTP(t, pool, runID)

	// Grab the admin session cookie and issue the parallel DELETEs with a plain
	// HTTP client (no testing.T calls from worker goroutines).
	var adminCookie string
	for _, c := range env.client.Jar.Cookies(serverURL(t, env)) {
		if c.Name == session.CookieName {
			adminCookie = c.Value
		}
	}
	if adminCookie == "" {
		t.Fatal("no admin session cookie")
	}
	const callers = 3
	var wg sync.WaitGroup
	type result struct {
		status int
		body   []byte
		err    error
	}
	results := make([]result, callers)
	client := &http.Client{Timeout: 20 * time.Second}
	wg.Add(callers)
	for i := 0; i < callers; i++ {
		go func(idx int) {
			defer wg.Done()
			req, reqErr := http.NewRequest(http.MethodDelete, env.server.URL+"/api/admin/test-fixtures/runs/"+runID, nil)
			if reqErr != nil {
				results[idx].err = reqErr
				return
			}
			req.Header.Set("Cookie", session.CookieName+"="+adminCookie)
			resp, doErr := client.Do(req)
			if doErr != nil {
				results[idx].err = doErr
				return
			}
			defer resp.Body.Close()
			body, _ := io.ReadAll(resp.Body)
			results[idx] = result{status: resp.StatusCode, body: body}
		}(i)
	}
	wg.Wait()
	totalDeleted := 0
	for i, res := range results {
		if res.err != nil {
			t.Fatalf("concurrent cleanup %d transport error: %v", i, res.err)
		}
		if res.status != http.StatusOK {
			t.Fatalf("concurrent cleanup %d status = %d, body %s", i, res.status, res.body)
		}
		var body map[string]any
		if err := json.Unmarshal(res.body, &body); err != nil {
			t.Fatalf("decode cleanup body: %v", err)
		}
		if body["state"] != "cleaned" {
			t.Errorf("cleanup %d state = %v, want cleaned", i, body["state"])
		}
		if n, ok := body["accountsDeleted"].(float64); ok {
			totalDeleted += int(n)
		}
	}
	if totalDeleted != 2 {
		t.Errorf("sum accountsDeleted over concurrent HTTP cleanups = %d, want 2", totalDeleted)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM audit_events WHERE event_type = 'test_fixture.run.cleanup' AND target_id = $1`, runID); n != 1 {
		t.Errorf("summary cleanup audits = %d, want 1", n)
	}
}

// TestTestFixturesCleanupRetryableOnUndrainedMailEngine: with a fake engine
// that fails DeleteAccount, DELETE returns 409 conflict (retryable), keeps the
// account, and leaves the run 'failed' + meta.retryable=true.
func TestTestFixturesCleanupRetryableOnUndrainedMailEngine(t *testing.T) {
	pool := requireDatabase(t)
	engine := newFakeMailEngine()
	engine.mu.Lock()
	engine.failDelete = true
	engine.deleteErr = errors.New("engine delete unavailable")
	engine.mu.Unlock()
	svc := mail.New(pool, mail.Config{
		Enabled: true, EngineURL: "http://fake", AdminUser: "admin@fde2e.com", AdminPassword: "fake-secret",
		Domain: "fde2e.com", Hostname: "mail.fde2e.com", AutoProvision: true,
		DefaultQuotaBytes: 512 << 20, MaxQuotaBytes: 2 << 30, WebmailURL: "https://mail.fde2e.com",
	}, engine, nil)
	env, _, _ := adminFixtureEnv(t, pool, func(cfg *httpapi.Config) {
		cfg.Mail = svc
		cfg.TestFixtures = httpapi.TestFixturesConfig{
			Enabled: true, TTLMinutes: 60,
			ReconcileTimeout: 300 * time.Millisecond, ReconcilePoll: 20 * time.Millisecond,
		}
	})
	scenario := fixtureScenarioJSON(t, map[string]any{
		"name":     "engine-http",
		"accounts": []map[string]any{{"key": "a", "capabilities": []string{"mail.basic"}}},
		"steps": []map[string]any{
			{"op": "create_mailbox", "account": "a", "label": "m", "localPart": "fxhm" + randomSuffix(t)},
			{"op": "reconcile_mail", "timeoutSeconds": 10},
		},
	})
	create := env.do(t, http.MethodPost, "/api/admin/test-fixtures/runs", scenario, nil)
	if create.status != http.StatusCreated {
		t.Fatalf("create status = %d, body %s", create.status, create.body)
	}
	created := decode(t, create.body)
	runID := created["run"].(map[string]any)["id"].(string)
	cleanupRunsHTTP(t, pool, runID)
	handles := created["handles"].(map[string]any)
	accountID := handles["accounts"].(map[string]any)["a"].(map[string]any)["id"].(string)

	del := env.do(t, http.MethodDelete, "/api/admin/test-fixtures/runs/"+runID, "", nil)
	if del.status != http.StatusConflict {
		t.Fatalf("undrained cleanup status = %d, want 409 (body %s)", del.status, del.body)
	}
	if decode(t, del.body)["code"] != "E_CONFLICT" {
		t.Errorf("undrained cleanup code = %v, want E_CONFLICT", decode(t, del.body)["code"])
	}
	// Account kept; run stays cleaning; no summary audit.
	if n := countRows(t, pool, `SELECT count(*) FROM accounts WHERE id = $1::uuid`, accountID); n != 1 {
		t.Errorf("account deleted while engine delete failing")
	}
	if n := countRows(t, pool, `SELECT count(*) FROM test_fixture_runs WHERE id = $1::uuid AND state = 'failed' AND meta->>'retryable' = 'true'`, runID); n != 1 {
		t.Errorf("run not left in retryable-failed state")
	}
	if n := countRows(t, pool, `SELECT count(*) FROM audit_events WHERE event_type = 'test_fixture.run.cleanup' AND target_id = $1`, runID); n != 0 {
		t.Errorf("summary cleanup audit written before completion")
	}
	// Engine recovers; retry succeeds.
	engine.mu.Lock()
	engine.failDelete = false
	engine.mu.Unlock()
	retry := env.do(t, http.MethodDelete, "/api/admin/test-fixtures/runs/"+runID, "", nil)
	if retry.status != http.StatusOK {
		t.Fatalf("retry cleanup status = %d, body %s", retry.status, retry.body)
	}
	if decode(t, retry.body)["state"] != "cleaned" {
		t.Errorf("retry body = %s", retry.body)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM accounts WHERE id = $1::uuid`, accountID); n != 0 {
		t.Errorf("account survived after confirmed engine delete")
	}
}

// TestTestFixturesTokenScopeTableEqual pins the duplicated scope whitelist
// equal to the httpapi one (only one source of truth may drift-proof this).
func TestTestFixturesTokenScopeTableEqual(t *testing.T) {
	// tokenScopeOrder is unexported; pin the fixture engine's copy against the
	// v1 whitelist literal so the two lists cannot drift apart.
	want := []string{
		"account:read", "dive:read", "dive:write", "models:read", "models:write",
		"tokenapi:read", "tokenapi:write", "tokenapi:reveal", "audit:read",
		"mail:read", "mail:write", "mail:send", "mail:admin", "sms:read", "sms:send", "sms:write",
		"domains:read", "domains:write", "pay:read", "pay:operate", "pay:secrets",
		"pay:reconcile", "pay:admin", "tunnels:read", "tunnels:write", "turn:read",
		"tokens:read", "tokens:write",
	}
	if len(testfixture.TokenScopeOrder) != len(want) {
		t.Fatalf("testfixture.TokenScopeOrder len = %d, want %d", len(testfixture.TokenScopeOrder), len(want))
	}
	for i, scope := range want {
		if testfixture.TokenScopeOrder[i] != scope {
			t.Errorf("scope[%d] = %q, want %q", i, testfixture.TokenScopeOrder[i], scope)
		}
	}
}

// TestTestFixturesAuditReadShowsRunFacts: the read-side audit allowlist keeps
// the fixture run facts (accounts count on create, state on cleanup, error on
// cleanup.fail) visible through GET /api/audit?all=1.
func TestTestFixturesAuditReadShowsRunFacts(t *testing.T) {
	pool := requireDatabase(t)
	env, _, _ := adminFixtureEnv(t, pool, fixtureEnabledConfig(60))
	scenario := fixtureScenarioJSON(t, map[string]any{
		"name":     "audit-read",
		"accounts": []map[string]any{{"key": "a"}, {"key": "b"}},
	})
	create := env.do(t, http.MethodPost, "/api/admin/test-fixtures/runs", scenario, nil)
	if create.status != http.StatusCreated {
		t.Fatalf("create status = %d, body %s", create.status, create.body)
	}
	runID := decode(t, create.body)["run"].(map[string]any)["id"].(string)
	cleanupRunsHTTP(t, pool, runID)

	// Seed a cleanup.fail row for the run (the real failure path is covered by
	// the testfixture package; here we only assert read-side visibility).
	if _, err := pool.Exec(context.Background(), `
		INSERT INTO audit_events (actor_name, event_type, target_kind, target_id, summary, severity, result, meta)
		VALUES ('fixtureadmin', 'test_fixture.run.cleanup.fail', 'test_fixture', $1, '清理测试夹具运行失败', 'warning', 'failed', $2::jsonb)`,
		runID, fmt.Sprintf(`{"runId":%q,"fixtureRunId":%q,"error":"engine not drained","reason":"cleanup_failed","password":"leak"}`, runID, runID)); err != nil {
		t.Fatalf("seed cleanup.fail audit: %v", err)
	}

	if del := env.do(t, http.MethodDelete, "/api/admin/test-fixtures/runs/"+runID, "", nil); del.status != http.StatusOK {
		t.Fatalf("cleanup status = %d, body %s", del.status, del.body)
	}
	// Read the fixture audits back through the admin audit feed.
	res := env.do(t, http.MethodGet, "/api/audit?type=test_fixture.run&all=1&pageSize=50", "", nil)
	if res.status != http.StatusOK {
		// The seeded admin may lack audit:read capability; admin bypasses
		// capabilities in the API, so a 403 here means a real regression.
		t.Fatalf("audit list status = %d, body %s", res.status, res.body)
	}
	items, _ := decode(t, res.body)["items"].([]any)
	var createMeta, cleanupMeta, failMeta map[string]any
	for _, raw := range items {
		item, _ := raw.(map[string]any)
		meta, _ := item["meta"].(map[string]any)
		switch item["type"] {
		case "test_fixture.run.create":
			if meta["runId"] == runID {
				createMeta = meta
			}
		case "test_fixture.run.cleanup":
			if meta["runId"] == runID {
				cleanupMeta = meta
			}
		case "test_fixture.run.cleanup.fail":
			if meta["runId"] == runID {
				failMeta = meta
			}
		}
	}
	if createMeta == nil {
		t.Fatalf("test_fixture.run.create not visible in audit feed")
	}
	if createMeta["accounts"] == nil || createMeta["accounts"].(float64) != 2 {
		t.Errorf("create audit meta.accounts = %v, want 2", createMeta["accounts"])
	}
	if cleanupMeta == nil {
		t.Fatalf("test_fixture.run.cleanup not visible in audit feed")
	}
	if cleanupMeta["state"] != "cleaned" {
		t.Errorf("cleanup audit meta.state = %v, want cleaned", cleanupMeta["state"])
	}
	if failMeta == nil {
		t.Fatalf("test_fixture.run.cleanup.fail not visible in audit feed")
	}
	if failMeta["error"] != "engine not drained" {
		t.Errorf("cleanup.fail audit meta.error = %v", failMeta["error"])
	}
	if _, leaked := failMeta["password"]; leaked {
		t.Errorf("audit read leaked password key: %v", failMeta)
	}
}

// TestTestFixturesCleanupRemovesMailboxCreateAuditFromHistory: mail.mailbox.create
// is audited against target_id=mailboxID. After a first cleanup soft-deletes
// the mailbox and the engine delete settles, a second cleanup's snapshot no
// longer sees that mailbox — the audit noise must STILL be removed because the
// mailbox belongs to a run account.
func TestTestFixturesCleanupRemovesMailboxCreateAuditFromHistory(t *testing.T) {
	pool := requireDatabase(t)
	engine := newFakeMailEngine()
	svc := mail.New(pool, mail.Config{
		Enabled: true, EngineURL: "http://fake", AdminUser: "admin@fde2e.com", AdminPassword: "fake-secret",
		Domain: "fde2e.com", Hostname: "mail.fde2e.com", AutoProvision: true,
		DefaultQuotaBytes: 512 << 20, MaxQuotaBytes: 2 << 30, WebmailURL: "https://mail.fde2e.com",
	}, engine, nil)
	env, _, _ := adminFixtureEnv(t, pool, func(cfg *httpapi.Config) {
		cfg.Mail = svc
		cfg.TestFixtures = httpapi.TestFixturesConfig{
			Enabled: true, TTLMinutes: 60,
			ReconcileTimeout: 10 * time.Second, ReconcilePoll: 20 * time.Millisecond,
		}
	})
	scenario := fixtureScenarioJSON(t, map[string]any{
		"name":     "mail-audit-history",
		"accounts": []map[string]any{{"key": "a", "capabilities": []string{"mail.basic"}}},
		"steps": []map[string]any{
			{"op": "create_mailbox", "account": "a", "label": "m", "localPart": "fxmh" + randomSuffix(t)},
			{"op": "reconcile_mail", "timeoutSeconds": 10},
		},
	})
	create := env.do(t, http.MethodPost, "/api/admin/test-fixtures/runs", scenario, nil)
	if create.status != http.StatusCreated {
		t.Fatalf("create status = %d, body %s", create.status, create.body)
	}
	created := decode(t, create.body)
	runID := created["run"].(map[string]any)["id"].(string)
	cleanupRunsHTTP(t, pool, runID)
	mailboxID := created["handles"].(map[string]any)["mailboxes"].(map[string]any)["m"].(map[string]any)["id"].(string)

	// The create audit references the mailbox id (not the run account).
	if n := countRows(t, pool, `SELECT count(*) FROM audit_events WHERE event_type = 'mail.mailbox.create' AND target_id = $1`, mailboxID); n != 1 {
		t.Fatalf("mail.mailbox.create audit for mailbox = %d, want 1", n)
	}

	del := env.do(t, http.MethodDelete, "/api/admin/test-fixtures/runs/"+runID, "", nil)
	if del.status != http.StatusOK {
		t.Fatalf("cleanup status = %d, body %s", del.status, del.body)
	}
	// The mailbox row is retained as deleted history, but its audit noise must
	// be gone after cleanup.
	if n := countRows(t, pool, `SELECT count(*) FROM audit_events WHERE event_type = 'mail.mailbox.create' AND target_id = $1`, mailboxID); n != 0 {
		t.Errorf("mail.mailbox.create audit survived cleanup: %d rows", n)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM audit_events WHERE target_id = $1`, mailboxID); n != 0 {
		t.Errorf("mailbox-targeted audit rows survived cleanup: %d", n)
	}
}

// TestTestFixturesCleanupTargetsAllRunMailboxesIncludingHistory: after a
// first cleanup leaves the delete job pending (retryable), a second cleanup
// after the engine settles must still delete the mailbox's audit rows even
// though the mailbox is now soft-deleted history.
func TestTestFixturesCleanupAuditRowsOnRetryAfterSoftDelete(t *testing.T) {
	pool := requireDatabase(t)
	engine := newFakeMailEngine()
	engine.mu.Lock()
	engine.failDelete = true
	engine.deleteErr = errors.New("engine delete unavailable")
	engine.mu.Unlock()
	svc := mail.New(pool, mail.Config{
		Enabled: true, EngineURL: "http://fake", AdminUser: "admin@fde2e.com", AdminPassword: "fake-secret",
		Domain: "fde2e.com", Hostname: "mail.fde2e.com", AutoProvision: true,
		DefaultQuotaBytes: 512 << 20, MaxQuotaBytes: 2 << 30, WebmailURL: "https://mail.fde2e.com",
	}, engine, nil)
	env, _, _ := adminFixtureEnv(t, pool, func(cfg *httpapi.Config) {
		cfg.Mail = svc
		cfg.TestFixtures = httpapi.TestFixturesConfig{
			Enabled: true, TTLMinutes: 60,
			ReconcileTimeout: 200 * time.Millisecond, ReconcilePoll: 20 * time.Millisecond,
		}
	})
	scenario := fixtureScenarioJSON(t, map[string]any{
		"name":     "mail-audit-retry",
		"accounts": []map[string]any{{"key": "a", "capabilities": []string{"mail.basic"}}},
		"steps": []map[string]any{
			{"op": "create_mailbox", "account": "a", "label": "m", "localPart": "fxmr" + randomSuffix(t)},
			{"op": "reconcile_mail", "timeoutSeconds": 10},
		},
	})
	create := env.do(t, http.MethodPost, "/api/admin/test-fixtures/runs", scenario, nil)
	if create.status != http.StatusCreated {
		t.Fatalf("create status = %d, body %s", create.status, create.body)
	}
	created := decode(t, create.body)
	runID := created["run"].(map[string]any)["id"].(string)
	cleanupRunsHTTP(t, pool, runID)
	mailboxID := created["handles"].(map[string]any)["mailboxes"].(map[string]any)["m"].(map[string]any)["id"].(string)

	// First cleanup: engine fails → 409 retryable; mailbox soft-deleted, audit stays.
	if del := env.do(t, http.MethodDelete, "/api/admin/test-fixtures/runs/"+runID, "", nil); del.status != http.StatusConflict {
		t.Fatalf("first cleanup status = %d, want 409 (body %s)", del.status, del.body)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM audit_events WHERE event_type = 'mail.mailbox.create' AND target_id = $1`, mailboxID); n != 1 {
		t.Fatalf("mailbox create audit lost before cleanup completed")
	}
	// Engine recovers; retry cleanup; the mailbox row is soft-deleted history by
	// now, yet its audit rows must be removed.
	engine.mu.Lock()
	engine.failDelete = false
	engine.mu.Unlock()
	if del := env.do(t, http.MethodDelete, "/api/admin/test-fixtures/runs/"+runID, "", nil); del.status != http.StatusOK {
		t.Fatalf("retry cleanup status = %d, body %s", del.status, del.body)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM audit_events WHERE event_type = 'mail.mailbox.create' AND target_id = $1`, mailboxID); n != 0 {
		t.Errorf("mail.mailbox.create audit survived retry cleanup: %d rows", n)
	}
}

// TestTestFixturesCleanupDoesNotAutoProvisionHTTP: HTTP-level P0-1 check — a run
// with account A (mailbox) + B (no mailbox) and a real unrelated internal
// human account: after create + cleanup, B has no mailbox, the real account
// has no mailbox, and the fake engine has zero remaining accounts.
func TestTestFixturesCleanupDoesNotAutoProvisionHTTP(t *testing.T) {
	pool := requireDatabase(t)
	engine := newFakeMailEngine()
	svc := mail.New(pool, mail.Config{
		Enabled: true, EngineURL: "http://fake", AdminUser: "admin@fde2e.com", AdminPassword: "fake-secret",
		Domain: "fde2e.com", Hostname: "mail.fde2e.com", AutoProvision: true,
		DefaultQuotaBytes: 512 << 20, MaxQuotaBytes: 2 << 30, WebmailURL: "https://mail.fde2e.com",
	}, engine, nil)
	env, _, _ := adminFixtureEnv(t, pool, func(cfg *httpapi.Config) {
		cfg.Mail = svc
		cfg.TestFixtures = httpapi.TestFixturesConfig{
			Enabled: true, TTLMinutes: 60,
			ReconcileTimeout: 10 * time.Second, ReconcilePoll: 20 * time.Millisecond,
		}
	})
	// Unrelated real internal human account without a mailbox.
	tag := randomSuffix(t)
	realID := seedAccount(t, pool, accountSeed{Username: "fxrealh" + tag, Password: "real password 12345", Realm: "internal", ActorKind: "human"})
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, _ = pool.Exec(ctx, `DELETE FROM mail_jobs WHERE mailbox_id IN (SELECT id FROM mailboxes WHERE owner_account_id = $1::uuid)`, realID)
		_, _ = pool.Exec(ctx, `DELETE FROM mail_addresses WHERE owner_id IN (SELECT id FROM mailboxes WHERE owner_account_id = $1::uuid)`, realID)
		_, _ = pool.Exec(ctx, `DELETE FROM mailboxes WHERE owner_account_id = $1::uuid`, realID)
		_, _ = pool.Exec(ctx, `DELETE FROM audit_events WHERE account_id = $1::uuid`, realID)
	})
	scenario := fixtureScenarioJSON(t, map[string]any{
		"name": "http-p0-targeted",
		"accounts": []map[string]any{
			{"key": "a", "capabilities": []string{"mail.basic"}},
			{"key": "b", "capabilities": []string{"chat.basic"}},
		},
		"steps": []map[string]any{
			{"op": "create_mailbox", "account": "a", "label": "a-mail", "localPart": "fxhp" + tag},
			{"op": "reconcile_mail", "timeoutSeconds": 10},
		},
	})
	create := env.do(t, http.MethodPost, "/api/admin/test-fixtures/runs", scenario, nil)
	if create.status != http.StatusCreated {
		t.Fatalf("create status = %d, body %s", create.status, create.body)
	}
	created := decode(t, create.body)
	runID := created["run"].(map[string]any)["id"].(string)
	cleanupRunsHTTP(t, pool, runID)
	accounts := created["handles"].(map[string]any)["accounts"].(map[string]any)
	bID := accounts["b"].(map[string]any)["id"].(string)
	if n := countRows(t, pool, `SELECT count(*) FROM mailboxes WHERE owner_account_id = $1::uuid`, bID); n != 0 {
		t.Errorf("run account B (no create_mailbox) got %d mailbox(es)", n)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM mailboxes WHERE owner_account_id = $1::uuid`, realID); n != 0 {
		t.Errorf("real account got %d mailbox(es) from fixture reconcile", n)
	}
	del := env.do(t, http.MethodDelete, "/api/admin/test-fixtures/runs/"+runID, "", nil)
	if del.status != http.StatusOK {
		t.Fatalf("cleanup status = %d, body %s", del.status, del.body)
	}
	engine.mu.Lock()
	// fakeMailEngine counts delete calls in engine.deleted and drops passwords;
	// its accounts map keeps the local→id pairing (mirrors the test fake shape).
	createdCount, deletedCount := engine.created, engine.deleted
	remainingPasswords := len(engine.passwords)
	engine.mu.Unlock()
	if remainingPasswords != 0 {
		t.Errorf("engine passwords remain (accounts not fully deleted): %v", engine.passwords)
	}
	if createdCount != deletedCount {
		t.Errorf("engine create/delete imbalance: created=%d deleted=%d", createdCount, deletedCount)
	}
}
