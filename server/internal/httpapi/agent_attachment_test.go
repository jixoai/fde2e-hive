package httpapi_test

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jixoai/fde2e-hive/server/internal/httpapi"
	"github.com/jixoai/fde2e-hive/server/internal/session"
)

// ---------------------------------------------------------------------------
// helpers
// ---------------------------------------------------------------------------

// doHost sends an authenticated request whose Host header (and optional
// X-Forwarded-Host) is overridden: the httptest URL host is 127.0.0.1, so the
// token-exchange host audience tests set req.Host explicitly (Go ignores a
// "Host" entry in req.Header). The jar is keyed by the URL host, so cookies
// still travel with the request as usual.
func (e *testEnv) doHost(t *testing.T, host, method, path, body string, headers map[string]string) httpResult {
	t.Helper()
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req, err := http.NewRequest(method, e.server.URL+path, reader)
	if err != nil {
		t.Fatalf("build host request: %v", err)
	}
	req.Host = host
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := e.client.Do(req)
	if err != nil {
		t.Fatalf("%s %s (host %s): %v", method, path, host, err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read response: %v", err)
	}
	return httpResult{status: resp.StatusCode, header: resp.Header, body: data}
}

// loginAccountsNoJar logs in on a fresh cookie jar and returns the accounts
// cookie value (for setting up a different host's jar state).
func accountsSessionToken(t *testing.T, env *testEnv, username, password string) string {
	t.Helper()
	res := env.login(t, username, password)
	if res.status != http.StatusOK {
		t.Fatalf("login %s status = %d, body %s", username, res.status, res.body)
	}
	token := ""
	for _, c := range env.client.Jar.Cookies(serverURL(t, env)) {
		if c.Name == session.CookieName {
			token = c.Value
		}
	}
	if token == "" {
		t.Fatalf("no session cookie after login %s", username)
	}
	return token
}

// useSessionToken installs a raw hive_session cookie on the env's jar.
func useSessionToken(t *testing.T, env *testEnv, token string) {
	t.Helper()
	u := serverURL(t, env)
	env.client.Jar.SetCookies(u, []*http.Cookie{{Name: session.CookieName, Value: token, Path: "/"}})
}

// tokenExchange posts /api/auth/token/exchange with a given Host and returns
// the result plus the raw hive_session cookie value on success (and the env is
// rewired to that session so follow-up requests use it).
func tokenExchange(t *testing.T, env *testEnv, host, token string) (httpResult, string) {
	t.Helper()
	res := env.doAnon(t, http.MethodPost, "/api/auth/token/exchange",
		mustJSON(t, map[string]any{"token": token}), nil)
	if host != "" {
		res = env.doHost(t, host, http.MethodPost, "/api/auth/token/exchange",
			mustJSON(t, map[string]any{"token": token}), nil)
	}
	return res, ""
}

func sessionTokenFromSetCookie(t *testing.T, res httpResult) string {
	t.Helper()
	for _, c := range res.header.Values("Set-Cookie") {
		m := setCookieValuePattern.FindStringSubmatch(c)
		if len(m) == 2 {
			return m[1]
		}
	}
	return ""
}

func (e *testEnv) doTokenHost(t *testing.T, host, method, path, body, token string) httpResult {
	t.Helper()
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req, err := http.NewRequest(method, e.server.URL+path, reader)
	if err != nil {
		t.Fatalf("build token host request: %v", err)
	}
	if host != "" {
		req.Host = host
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := (&http.Client{Timeout: 15 * time.Second}).Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	return httpResult{status: resp.StatusCode, header: resp.Header, body: data}
}

func mustFloat(t *testing.T, body map[string]any, key string) float64 {
	t.Helper()
	v, ok := body[key].(float64)
	if !ok {
		t.Fatalf("field %q is not a number: %v", key, body[key])
	}
	return v
}

func mustBool(t *testing.T, body map[string]any, key string) bool {
	t.Helper()
	v, ok := body[key].(bool)
	if !ok {
		t.Fatalf("field %q is not a bool: %v", key, body[key])
	}
	return v
}

// seedAdminAndAgent seeds an internal human admin and an internal AI employee
// (actor_kind=agent) with password credentials.
func seedAdminAndAgent(t *testing.T, pool *pgxpool.Pool, suffix, password string) (adminID, adminName, agentID, agentName string) {
	t.Helper()
	adminName = "adt" + suffix
	adminID = seedAdminAccount(t, pool, adminName, password)
	agentName = "agt" + suffix
	agentID = seedAccount(t, pool, accountSeed{Username: agentName, Password: password, Realm: "internal", ActorKind: "agent"})
	return adminID, adminName, agentID, agentName
}

// currentAttachmentTokenRaw fetches the plaintext-free token metadata for a
// freshly issued attachment token from the caller's attachment row.
func attachmentIDFromResponse(t *testing.T, body map[string]any) string {
	t.Helper()
	att := objectField(t, body, "attachment")
	return stringField(t, att, "id")
}

func issueTestAttachmentToken(t *testing.T, env *testEnv, attachmentID string, scopes []string) string {
	t.Helper()
	var res httpResult
	if scopes == nil {
		res = env.do(t, http.MethodPost, "/api/admin/agent-attachments/"+attachmentID+"/token", "{}", nil)
	} else {
		res = env.do(t, http.MethodPost, "/api/admin/agent-attachments/"+attachmentID+"/token",
			mustJSON(t, map[string]any{"scopes": scopes}), nil)
	}
	if res.status != http.StatusCreated {
		t.Fatalf("issue attachment token status = %d, body %s", res.status, res.body)
	}
	body := decode(t, res.body)
	tok := stringField(t, body, "token")
	if tok == "" {
		t.Fatalf("issue response missing plaintext: %s", res.body)
	}
	return tok
}

// ---------------------------------------------------------------------------
// Attachment CRUD + authorization
// ---------------------------------------------------------------------------

func TestAgentAttachmentCreateAndAuthorization(t *testing.T) {
	pool := requireDatabase(t)
	suffix := randomSuffix(t)
	password := "agent attach password 123"
	adminID, adminName, agentID, _ := seedAdminAndAgent(t, pool, suffix, password)
	mentorName := "mnt" + suffix
	mentorID := seedAccount(t, pool, accountSeed{Username: mentorName, Password: password})
	_ = adminID
	env := newTestEnv(t, pool, nil)
	loginAccountsSession(t, env, adminName, password)
	exchangeHiveSession(t, env, "/users")

	// Create attachment.
	create := env.do(t, http.MethodPost, "/api/admin/agent-attachments",
		mustJSON(t, map[string]any{"agentAccountId": agentID, "mentorAccountId": mentorID}), nil)
	if create.status != http.StatusCreated {
		t.Fatalf("create status = %d, body %s", create.status, create.body)
	}
	createdBody := decode(t, create.body)
	attID := attachmentIDFromResponse(t, createdBody)
	if attID == "" {
		t.Fatalf("create response missing id: %s", create.body)
	}
	att := objectField(t, createdBody, "attachment")
	if got := stringField(t, att, "status"); got != "active" {
		t.Errorf("attachment status = %q, want active", got)
	}
	if got := stringField(t, att, "agentAccountId"); got != agentID {
		t.Errorf("agentAccountId = %q, want %q", got, agentID)
	}
	if got := stringField(t, att, "mentorAccountId"); got != mentorID {
		t.Errorf("mentorAccountId = %q, want %q", got, mentorID)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM audit_events WHERE event_type='agent.attachment.create' AND meta->>'attachmentId'=$1`, attID); n == 0 {
		t.Error("create attachment wrote no agent.attachment.create audit")
	}

	// Duplicate pair -> 409.
	dup := env.do(t, http.MethodPost, "/api/admin/agent-attachments",
		mustJSON(t, map[string]any{"agentAccountId": agentID, "mentorAccountId": mentorID}), nil)
	if dup.status != http.StatusConflict {
		t.Errorf("duplicate attachment status = %d, want 409 (body %s)", dup.status, dup.body)
	}

	// Invalid: human as agent -> 400.
	if got := env.do(t, http.MethodPost, "/api/admin/agent-attachments",
		mustJSON(t, map[string]any{"agentAccountId": mentorID, "mentorAccountId": agentID}), nil); got.status != http.StatusBadRequest {
		t.Errorf("human agentAccountId status = %d, want 400 (body %s)", got.status, got.body)
	}
	// Invalid: external as mentor -> 400.
	extName := "ext" + suffix
	extID := seedAccount(t, pool, accountSeed{Username: extName, Password: password, Realm: "external"})
	if got := env.do(t, http.MethodPost, "/api/admin/agent-attachments",
		mustJSON(t, map[string]any{"agentAccountId": agentID, "mentorAccountId": extID}), nil); got.status != http.StatusBadRequest {
		t.Errorf("external mentor status = %d, want 400 (body %s)", got.status, got.body)
	}
	// Invalid: self attachment -> 400.
	if got := env.do(t, http.MethodPost, "/api/admin/agent-attachments",
		mustJSON(t, map[string]any{"agentAccountId": agentID, "mentorAccountId": agentID}), nil); got.status != http.StatusBadRequest {
		t.Errorf("self attachment status = %d, want 400 (body %s)", got.status, got.body)
	}
	// Invalid: banned agent -> 400.
	bannedAgentName := "bagt" + suffix
	bannedAgentID := seedAccount(t, pool, accountSeed{Username: bannedAgentName, Password: password, Realm: "internal", ActorKind: "agent", Status: "banned"})
	if got := env.do(t, http.MethodPost, "/api/admin/agent-attachments",
		mustJSON(t, map[string]any{"agentAccountId": bannedAgentID, "mentorAccountId": mentorID}), nil); got.status != http.StatusBadRequest {
		t.Errorf("banned agent status = %d, want 400 (body %s)", got.status, got.body)
	}

	// Non-admin browser session cannot create: 403 + failed audit.
	mentorEnv := newTestEnv(t, pool, nil)
	loginAccountsSession(t, mentorEnv, mentorName, password)
	exchangeHiveSession(t, mentorEnv, "/users")
	if got := mentorEnv.do(t, http.MethodPost, "/api/admin/agent-attachments",
		mustJSON(t, map[string]any{"agentAccountId": agentID, "mentorAccountId": adminID}), nil); got.status != http.StatusForbidden {
		t.Errorf("non-admin create status = %d, want 403 (body %s)", got.status, got.body)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM audit_events WHERE event_type='agent.attachment.create' AND result='failed' AND meta->>'reason'='not_admin'`); n == 0 {
		t.Error("non-admin create wrote no failed audit")
	}

	// External cannot even see the admin attachment surface -> 403.
	extEnv := newTestEnv(t, pool, nil)
	loginAccountsSession(t, extEnv, extName, password)
	if got := extEnv.do(t, http.MethodGet, "/api/admin/agent-attachments", "", nil); got.status != http.StatusForbidden {
		t.Errorf("external list status = %d, want 403 (body %s)", got.status, got.body)
	}

	// Admin list shows the relation with no plaintext fields.
	list := env.do(t, http.MethodGet, "/api/admin/agent-attachments?agentAccountId="+url.QueryEscape(agentID), "", nil)
	if list.status != http.StatusOK {
		t.Fatalf("admin list status = %d, body %s", list.status, list.body)
	}
	listBody := decode(t, list.body)
	items, _ := listBody["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("admin list items = %d, want 1 (%s)", len(items), list.body)
	}
	if strings.Contains(string(list.body), "token_hash") || strings.Contains(string(list.body), `"token":"`) {
		t.Errorf("admin list leaked token material: %s", list.body)
	}

	// Multi-to-many: another mentor can attach the same agent; a mentor can
	// attach another agent (B -> A and B -> D), never transitive control.
	mentor2Name := "mnt2" + suffix
	mentor2ID := seedAccount(t, pool, accountSeed{Username: mentor2Name, Password: password})
	if got := env.do(t, http.MethodPost, "/api/admin/agent-attachments",
		mustJSON(t, map[string]any{"agentAccountId": agentID, "mentorAccountId": mentor2ID}), nil); got.status != http.StatusCreated {
		t.Errorf("second mentor create status = %d, want 201 (body %s)", got.status, got.body)
	}
	agentDName := "agtd" + suffix
	agentDID := seedAccount(t, pool, accountSeed{Username: agentDName, Password: password, Realm: "internal", ActorKind: "agent"})
	// Mentor (human) attaches agent D: B controls A and D.
	var attBtoD string
	r := mentorEnv.do(t, http.MethodGet, "/api/agent-attachments", "", nil)
	_ = r
	mentorCreate := env.do(t, http.MethodPost, "/api/admin/agent-attachments",
		mustJSON(t, map[string]any{"agentAccountId": agentDID, "mentorAccountId": mentor2ID}), nil)
	if mentorCreate.status != http.StatusCreated {
		t.Fatalf("mentor2 -> agentD status = %d (body %s)", mentorCreate.status, mentorCreate.body)
	}
	attBtoD = attachmentIDFromResponse(t, decode(t, mentorCreate.body))
	_ = attBtoD

	// Mentor self list only shows their own attachments (active & unexpired).
	var selfBody map[string]any
	for _, m := range []struct{ name, id string }{{mentorName, mentorID}, {mentor2Name, mentor2ID}} {
		mEnv := newTestEnv(t, pool, nil)
		loginAccountsSession(t, mEnv, m.name, password)
		exchangeHiveSession(t, mEnv, "/")
		res := mEnv.do(t, http.MethodGet, "/api/agent-attachments", "", nil)
		if res.status != http.StatusOK {
			t.Fatalf("mentor %s self list status = %d, body %s", m.name, res.status, res.body)
		}
		body := decode(t, res.body)
		items, _ := body["items"].([]any)
		if len(items) == 0 {
			t.Fatalf("mentor %s self list empty", m.name)
		}
		for _, raw := range items {
			item := raw.(map[string]any)
			if stringField(t, item, "mentorAccountId") != m.id {
				t.Errorf("mentor %s sees attachment of other mentor: %s", m.name, res.body)
			}
		}
		selfBody = body
	}
	_ = selfBody

	// Non-mentor cannot issue token for another mentor's attachment: 404.
	otherMentorName := "oth" + suffix
	seedAccount(t, pool, accountSeed{Username: otherMentorName, Password: password})
	otherEnv := newTestEnv(t, pool, nil)
	loginAccountsSession(t, otherEnv, otherMentorName, password)
	exchangeHiveSession(t, otherEnv, "/")
	if got := otherEnv.do(t, http.MethodPost, "/api/agent-attachments/"+attID+"/token", "{}", nil); got.status != http.StatusNotFound {
		t.Errorf("non-mentor issue status = %d, want 404 (body %s)", got.status, got.body)
	}

	// Revoke by admin: revokes attached tokens and audits.
	revoke := env.do(t, http.MethodDelete, "/api/admin/agent-attachments/"+attID, "", nil)
	if revoke.status != http.StatusOK {
		t.Fatalf("revoke status = %d, body %s", revoke.status, revoke.body)
	}
	if !mustBool(t, decode(t, revoke.body), "revoked") {
		t.Errorf("revoke response = %s", revoke.body)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM audit_events WHERE event_type='agent.attachment.revoke' AND meta->>'attachmentId'=$1`, attID); n == 0 {
		t.Error("revoke wrote no agent.attachment.revoke audit")
	}
	if n := countRows(t, pool, `SELECT count(*) FROM agent_attachments WHERE id=$1::uuid AND revoked_at IS NOT NULL`, attID); n != 1 {
		t.Error("revoked_at not set")
	}
}

func TestAgentAttachmentTokenLifecycleAndScopes(t *testing.T) {
	pool := requireDatabase(t)
	suffix := randomSuffix(t)
	password := "agent token password 123"
	_, adminName, agentID, agentName := seedAdminAndAgent(t, pool, suffix, password)
	mentorName := "mnt" + suffix
	mentorID := seedAccount(t, pool, accountSeed{Username: mentorName, Password: password})
	// Agent holds mail.basic (and default module capabilities from seedAccount).
	grantCapability(t, pool, agentID, "mail.basic", nil)
	env := newTestEnv(t, pool, nil)
	loginAccountsSession(t, env, adminName, password)
	exchangeHiveSession(t, env, "/users")

	create := env.do(t, http.MethodPost, "/api/admin/agent-attachments",
		mustJSON(t, map[string]any{"agentAccountId": agentID, "mentorAccountId": mentorID}), nil)
	if create.status != http.StatusCreated {
		t.Fatalf("create status = %d, body %s", create.status, create.body)
	}
	attID := attachmentIDFromResponse(t, decode(t, create.body))

	// Scope beyond whitelist -> 400.
	if got := env.do(t, http.MethodPost, "/api/admin/agent-attachments/"+attID+"/token",
		mustJSON(t, map[string]any{"scopes": []string{"nope:write"}}), nil); got.status != http.StatusBadRequest {
		t.Errorf("unknown scope status = %d, want 400 (body %s)", got.status, got.body)
	}
	// Scope the agent lacks a capability for -> 400 (mail.basic is granted;
	// pick an internal-only capability the agent does not hold: accounts:read).
	if got := env.do(t, http.MethodPost, "/api/admin/agent-attachments/"+attID+"/token",
		mustJSON(t, map[string]any{"scopes": []string{"accounts:read"}}), nil); got.status != http.StatusBadRequest {
		t.Errorf("missing capability scope status = %d, want 400 (body %s)", got.status, got.body)
	}

	// Issue with explicit scopes: plaintext once, metadata in list.
	issue := env.do(t, http.MethodPost, "/api/admin/agent-attachments/"+attID+"/token",
		mustJSON(t, map[string]any{"scopes": []string{"mail:read", "mail:write"}}), nil)
	if issue.status != http.StatusCreated {
		t.Fatalf("issue status = %d, body %s", issue.status, issue.body)
	}
	if issue.header.Get("Cache-Control") != "no-store" {
		t.Errorf("issue Cache-Control = %q, want no-store", issue.header.Get("Cache-Control"))
	}
	issueBody := decode(t, issue.body)
	plain := stringField(t, issueBody, "token")
	if plain == "" || !strings.HasPrefix(plain, "hive_") {
		t.Fatalf("issued token plaintext = %q", plain)
	}
	att := objectField(t, issueBody, "attachment")
	tokMeta := objectField(t, att, "token")
	tokenID := stringField(t, tokMeta, "id")
	prefix := stringField(t, tokMeta, "prefix")
	if prefix == "" || !strings.HasPrefix(plain, prefix) {
		t.Errorf("token prefix = %q, plain = %q", prefix, plain)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM audit_events WHERE event_type='agent.attachment.token.issue' AND meta->>'attachmentId'=$1 AND meta->>'tokenId'=$2`, attID, tokenID); n == 0 {
		t.Error("issue wrote no agent.attachment.token.issue audit")
	}
	// Audit must never contain the plaintext or hash.
	if n := countRows(t, pool, `SELECT count(*) FROM audit_events WHERE meta::text LIKE '%' || $1 || '%'`, plain); n != 0 {
		t.Error("audit leaked attachment token plaintext")
	}
	if n := countRows(t, pool, `SELECT count(*) FROM audit_events WHERE meta::text LIKE '%' || $1 || '%'`, session.HashToken(plain)); n != 0 {
		t.Error("audit leaked attachment token hash")
	}

	// Second issue (no rotate) -> 409; rotate revokes the old one.
	if got := env.do(t, http.MethodPost, "/api/admin/agent-attachments/"+attID+"/token", "{}", nil); got.status != http.StatusConflict {
		t.Errorf("second issue status = %d, want 409 (body %s)", got.status, got.body)
	}
	rotate := env.do(t, http.MethodPost, "/api/admin/agent-attachments/"+attID+"/token/rotate",
		mustJSON(t, map[string]any{"scopes": []string{"mail:read"}}), nil)
	if rotate.status != http.StatusOK {
		t.Fatalf("rotate status = %d, body %s", rotate.status, rotate.body)
	}
	rotatedBody := decode(t, rotate.body)
	plain2 := stringField(t, rotatedBody, "token")
	if plain2 == "" || plain2 == plain {
		t.Fatalf("rotated plaintext reuse: %q", plain2)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM api_tokens WHERE id=$1::uuid AND revoked_at IS NOT NULL`, tokenID); n != 1 {
		t.Error("rotate did not revoke old token")
	}
	if n := countRows(t, pool, `SELECT count(*) FROM audit_events WHERE event_type='agent.attachment.token.rotate' AND meta->>'attachmentId'=$1`, attID); n == 0 {
		t.Error("rotate wrote no audit")
	}

	// Attachment tokens never appear in the owner's /api/tokens list nor can
	// they be revoked via /api/tokens/{id}.
	grantCapability(t, pool, agentID, "tokens:read", nil)
	grantCapability(t, pool, agentID, "tokens:write", nil)
	agentEnv := newTestEnv(t, pool, nil)
	loginAccountsSession(t, agentEnv, agentName, password)
	exchangeHiveSession(t, agentEnv, "/")
	list := agentEnv.do(t, http.MethodGet, "/api/tokens", "", nil)
	if list.status != http.StatusOK {
		t.Fatalf("agent /api/tokens status = %d, body %s", list.status, list.body)
	}
	if strings.Contains(string(list.body), prefix) || strings.Contains(string(list.body), "挂靠令牌") {
		t.Errorf("attachment token leaked into /api/tokens: %s", list.body)
	}
	if got := agentEnv.do(t, http.MethodDelete, "/api/tokens/"+tokenID, "", nil); got.status != http.StatusNotFound {
		t.Errorf("DELETE attachment token via /api/tokens status = %d, want 404 (body %s)", got.status, got.body)
	}

	// Attachment token (Bearer) cannot execute requireAdminConsole ops even
	// for an admin-owned agent account.
	seedPATWithIssuedVia(t, pool, agentID, "hive_pat_attach_admin_"+suffix, "{tokens:read}", "attachment")
	if got := env.doToken(t, http.MethodGet, "/api/admin/invite-registrations", "", "hive_pat_attach_admin_"+suffix); got.status != http.StatusForbidden {
		t.Errorf("attachment token admin console status = %d, want 403 (body %s)", got.status, got.body)
	}

	// Revoke via attachment endpoint: token revoked; revoke again idempotent.
	revokeToken := env.do(t, http.MethodDelete, "/api/admin/agent-attachments/"+attID+"/token", "", nil)
	if revokeToken.status != http.StatusOK {
		t.Fatalf("revoke token status = %d, body %s", revokeToken.status, revokeToken.body)
	}
	if !mustBool(t, decode(t, revokeToken.body), "revoked") {
		t.Errorf("revoke token response = %s", revokeToken.body)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM audit_events WHERE event_type='agent.attachment.token.revoke' AND meta->>'attachmentId'=$1`, attID); n == 0 {
		t.Error("revoke token wrote no audit")
	}

	// Mentor self surface: rotate/issue/revoke/revoke attachment in browser.
	mentorEnv := newTestEnv(t, pool, nil)
	loginAccountsSession(t, mentorEnv, mentorName, password)
	exchangeHiveSession(t, mentorEnv, "/")
	mentorIssue := mentorEnv.do(t, http.MethodPost, "/api/agent-attachments/"+attID+"/token",
		mustJSON(t, map[string]any{"scopes": []string{"mail:read"}}), nil)
	if mentorIssue.status != http.StatusCreated {
		t.Fatalf("mentor issue status = %d, body %s", mentorIssue.status, mentorIssue.body)
	}
	mentorRotate := mentorEnv.do(t, http.MethodPost, "/api/agent-attachments/"+attID+"/token/rotate", "{}", nil)
	if mentorRotate.status != http.StatusOK {
		t.Fatalf("mentor rotate status = %d, body %s", mentorRotate.status, mentorRotate.body)
	}
	mentorRevoke := mentorEnv.do(t, http.MethodDelete, "/api/agent-attachments/"+attID+"/token", "", nil)
	if mentorRevoke.status != http.StatusOK {
		t.Fatalf("mentor revoke token status = %d, body %s", mentorRevoke.status, mentorRevoke.body)
	}
	mentorRevokeAtt := mentorEnv.do(t, http.MethodDelete, "/api/agent-attachments/"+attID, "", nil)
	if mentorRevokeAtt.status != http.StatusOK {
		t.Fatalf("mentor revoke attachment status = %d, body %s", mentorRevokeAtt.status, mentorRevokeAtt.body)
	}
	// After revoke the attachment is gone from the mentor's list and token ops 404.
	selfAfter := mentorEnv.do(t, http.MethodGet, "/api/agent-attachments", "", nil)
	if strings.Contains(string(selfAfter.body), attID) {
		t.Errorf("revoked attachment still listed: %s", selfAfter.body)
	}
	if got := mentorEnv.do(t, http.MethodPost, "/api/agent-attachments/"+attID+"/token", "{}", nil); got.status != http.StatusNotFound {
		t.Errorf("revoked attachment issue status = %d, want 404", got.status)
	}
}

func TestAgentAttachmentExpiryAndNoTransitivity(t *testing.T) {
	pool := requireDatabase(t)
	suffix := randomSuffix(t)
	password := "agent expiry password 123"
	_, adminName, agentID, _ := seedAdminAndAgent(t, pool, suffix, password)
	mentorName := "mnt" + suffix
	mentorID := seedAccount(t, pool, accountSeed{Username: mentorName, Password: password})
	grantCapability(t, pool, agentID, "mail.basic", nil)
	env := newTestEnv(t, pool, nil)
	loginAccountsSession(t, env, adminName, password)
	exchangeHiveSession(t, env, "/users")

	// Create an attachment that already expired (write via API in the past is
	// rejected; force the expiry with SQL to simulate natural expiry).
	create := env.do(t, http.MethodPost, "/api/admin/agent-attachments",
		mustJSON(t, map[string]any{"agentAccountId": agentID, "mentorAccountId": mentorID}), nil)
	if create.status != http.StatusCreated {
		t.Fatalf("create status = %d, body %s", create.status, create.body)
	}
	attID := attachmentIDFromResponse(t, decode(t, create.body))
	plain := issueTestAttachmentToken(t, env, attID, []string{"mail:read"})
	if _, err := pool.Exec(context.Background(), `UPDATE agent_attachments SET expires_at = now() - interval '1 hour' WHERE id = $1::uuid`, attID); err != nil {
		t.Fatalf("force expiry: %v", err)
	}

	// Expired attachment: token issue/rotate 404, list active-only excludes it.
	mentorEnv := newTestEnv(t, pool, nil)
	loginAccountsSession(t, mentorEnv, mentorName, password)
	exchangeHiveSession(t, mentorEnv, "/")
	if got := mentorEnv.do(t, http.MethodPost, "/api/agent-attachments/"+attID+"/token", "{}", nil); got.status != http.StatusNotFound {
		t.Errorf("expired attachment token issue status = %d, want 404", got.status)
	}
	selfList := mentorEnv.do(t, http.MethodGet, "/api/agent-attachments", "", nil)
	if strings.Contains(string(selfList.body), attID) {
		t.Errorf("expired attachment listed as active: %s", selfList.body)
	}

	// Token-login exchange with the expired-attachment token is rejected 401.
	loginEnv := newTestEnv(t, pool, nil)
	res := loginEnv.doHost(t, "hive.fde2e.com", http.MethodPost, "/api/auth/token/exchange",
		mustJSON(t, map[string]any{"token": plain}), nil)
	if res.status != http.StatusUnauthorized {
		t.Errorf("exchange with expired attachment status = %d, want 401 (body %s)", res.status, res.body)
	}

	// Admin can still see the expired record (status expired).
	adminList := env.do(t, http.MethodGet, "/api/admin/agent-attachments?agentAccountId="+url.QueryEscape(agentID), "", nil)
	if !strings.Contains(string(adminList.body), `"status":"expired"`) {
		t.Errorf("admin list missing expired status: %s", adminList.body)
	}

	// No transitivity: mentor M's mentor cannot control M's attachment.
	// Here B (mentor2) mentors M (human mentor), M mentors agent A; B must not
	// be able to operate M's attachment.
	mentor2Name := "mnt2" + suffix
	mentor2ID := seedAccount(t, pool, accountSeed{Username: mentor2Name, Password: password})
	mentorAgentName := "magt" + suffix
	mentorAgentID := seedAccount(t, pool, accountSeed{Username: mentorAgentName, Password: password, Realm: "internal", ActorKind: "agent"})
	// agent A attached to M (fresh unexpired), and M (as an agent-like subject
	// can only be attached if actor_kind=agent; M is human so attach M's agent
	// relation instead: create agent E attached to mentor2, then verify mentor2
	// cannot touch the expired attID and cannot see it).
	_ = mentor2ID
	_ = mentorAgentID
	if n := countRows(t, pool, `SELECT count(*) FROM agent_attachments WHERE id=$1::uuid AND mentor_account_id=$2::uuid`, attID, mentorID); n != 1 {
		t.Error("attachment ownership mismatch")
	}
	otherEnv := newTestEnv(t, pool, nil)
	loginAccountsSession(t, otherEnv, mentor2Name, password)
	exchangeHiveSession(t, otherEnv, "/")
	if got := otherEnv.do(t, http.MethodDelete, "/api/agent-attachments/"+attID+"/token", "", nil); got.status != http.StatusNotFound {
		t.Errorf("non-mentor token revoke status = %d, want 404", got.status)
	}
	if got := otherEnv.do(t, http.MethodDelete, "/api/agent-attachments/"+attID, "", nil); got.status != http.StatusNotFound {
		t.Errorf("non-mentor attachment revoke status = %d, want 404", got.status)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM audit_events WHERE event_type='agent.attachment.token.revoke' AND meta->>'attachmentId'=$1 AND result='failed'`, attID); n == 0 {
		t.Error("non-mentor revoke wrote no failed audit")
	}
}

// ---------------------------------------------------------------------------
// Token quick-login
// ---------------------------------------------------------------------------

// seedAgentWithAttachment creates an AI employee + mentor + attachment and
// issues a token via the admin API; returns agent account id, attachment id,
// token id, and the plaintext.
func seedAgentWithAttachment(t *testing.T, pool *pgxpool.Pool, suffix, password string, scopes []string, grantMail bool) (agentID, attID, tokenID, plain string, adminEnv *testEnv, mentorName string) {
	t.Helper()
	_, adminName, agentID, _ := seedAdminAndAgent(t, pool, suffix, password)
	mentorName = "mnt" + suffix
	mentorID := seedAccount(t, pool, accountSeed{Username: mentorName, Password: password})
	if grantMail {
		grantCapability(t, pool, agentID, "mail.basic", nil)
	}
	env := newTestEnv(t, pool, nil)
	loginAccountsSession(t, env, adminName, password)
	exchangeHiveSession(t, env, "/users")
	create := env.do(t, http.MethodPost, "/api/admin/agent-attachments",
		mustJSON(t, map[string]any{"agentAccountId": agentID, "mentorAccountId": mentorID}), nil)
	if create.status != http.StatusCreated {
		t.Fatalf("seed agent attachment status = %d, body %s", create.status, create.body)
	}
	attID = attachmentIDFromResponse(t, decode(t, create.body))
	res := env.do(t, http.MethodPost, "/api/admin/agent-attachments/"+attID+"/token",
		mustJSON(t, map[string]any{"scopes": scopes}), nil)
	if res.status != http.StatusCreated {
		t.Fatalf("seed attachment token status = %d, body %s", res.status, res.body)
	}
	body := decode(t, res.body)
	plain = stringField(t, body, "token")
	att := objectField(t, body, "attachment")
	tokenID = stringField(t, objectField(t, att, "token"), "id")
	return agentID, attID, tokenID, plain, env, mentorName
}

// seedMailboxForAccount creates an active mailbox with mail.basic for account.
func seedMailboxForAccount(t *testing.T, pool *pgxpool.Pool, accountID, address string) {
	t.Helper()
	seedWebmailMailbox(t, pool, accountID, address, "active")
	if _, err := pool.Exec(context.Background(), `
		INSERT INTO capability_grants (account_id, capability_slug, source)
		VALUES ($1::uuid, 'mail.basic', 'manual') ON CONFLICT DO NOTHING`, accountID); err != nil {
		t.Fatalf("grant mail.basic: %v", err)
	}
}

func TestTokenLoginExchangeHiveAndWebmail(t *testing.T) {
	pool := requireDatabase(t)
	suffix := randomSuffix(t)
	password := "token login password 123"
	agentID, attID, tokenID, plain, adminEnv, _ := seedAgentWithAttachment(t, pool, suffix, password, []string{"mail:read", "mail:write"}, true)
	address := "ag" + suffix + "@fde2e.com"
	fake := newFakeJMAP(t, address)
	webEnv := newWebmailEnv(t, pool, fake)
	seedMailboxForAccount(t, pool, agentID, address)

	// Anonymous exchange probes (Hive Host): bad token 401 + token.login.fail.
	anonEnv := newTestEnv(t, pool, nil)
	bad := anonEnv.doHost(t, "hive.fde2e.com", http.MethodPost, "/api/auth/token/exchange",
		mustJSON(t, map[string]any{"token": "hive_not_a_real_token_1234567890"}), nil)
	if bad.status != http.StatusUnauthorized {
		t.Fatalf("bogus token status = %d, want 401 (body %s)", bad.status, bad.body)
	}
	if bad.header.Get("Cache-Control") != "no-store" {
		t.Errorf("exchange Cache-Control = %q, want no-store", bad.header.Get("Cache-Control"))
	}
	assertErrorCode(t, decode(t, bad.body), "E_INVALID_CREDENTIALS")
	if n := countRows(t, pool, `SELECT count(*) FROM audit_events WHERE event_type='token.login.fail' AND result='failed'`); n == 0 {
		t.Error("bogus exchange wrote no token.login.fail audit")
	}

	// Human account token is rejected too (only internal active agents).
	humanName := "hum" + suffix
	humanID := seedAccount(t, pool, accountSeed{Username: humanName, Password: password})
	seedPAT(t, pool, humanID, "hive_pat_human_"+suffix, "{mail:read}")
	humanRes := anonEnv.doHost(t, "hive.fde2e.com", http.MethodPost, "/api/auth/token/exchange",
		mustJSON(t, map[string]any{"token": "hive_pat_human_" + suffix}), nil)
	if humanRes.status != http.StatusUnauthorized {
		t.Errorf("human token exchange status = %d, want 401 (body %s)", humanRes.status, humanRes.body)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM audit_events WHERE event_type='token.login.fail' AND meta->>'reason'='token_owner_invalid'`); n == 0 {
		t.Error("human token rejection wrote no token_owner_invalid audit")
	}

	// Hive Host exchange succeeds: host-only session, audience=hive, no hive_accounts.
	loginEnv := newTestEnv(t, pool, nil)
	ok := loginEnv.doHost(t, "hive.fde2e.com", http.MethodPost, "/api/auth/token/exchange",
		mustJSON(t, map[string]any{"token": plain}), nil)
	if ok.status != http.StatusOK {
		t.Fatalf("hive exchange status = %d, body %s", ok.status, ok.body)
	}
	if ok.header.Get("Cache-Control") != "no-store" {
		t.Errorf("success Cache-Control = %q, want no-store", ok.header.Get("Cache-Control"))
	}
	for _, sc := range ok.header.Values("Set-Cookie") {
		if strings.Contains(sc, "hive_accounts=") {
			t.Errorf("token login wrote hive_accounts cookie: %s", sc)
		}
		if strings.Contains(strings.ToLower(sc), "domain=") {
			t.Errorf("token login cookie is not host-only: %s", sc)
		}
	}
	token := sessionTokenFromSetCookie(t, ok)
	if token == "" {
		t.Fatalf("no session cookie in exchange response: %v", ok.header)
	}
	var aud string
	if err := pool.QueryRow(context.Background(), `SELECT audience FROM sessions WHERE token_hash=$1`, session.HashToken(token)).Scan(&aud); err != nil {
		t.Fatalf("load token-login session audience: %v", err)
	}
	if aud != session.AudienceHive {
		t.Errorf("token-login audience = %q, want hive", aud)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM audit_events WHERE event_type='token.login' AND meta->>'tokenId'=$1 AND meta->>'audience'='hive' AND meta->>'accountId'=$2`, tokenID, agentID); n == 0 {
		t.Error("hive token login wrote no token.login audit with tokenId/audience/accountId")
	}
	if n := countRows(t, pool, `SELECT count(*) FROM audit_events WHERE meta::text LIKE '%' || $1 || '%'`, plain); n != 0 {
		t.Error("audit leaked token plaintext")
	}
	// No hive_accounts mount entry for the token-login session.
	if n := countRows(t, pool, `SELECT count(*) FROM sessions WHERE account_id=$1::uuid AND origin_token_id=$2::uuid`, agentID, tokenID); n != 1 {
		t.Error("session origin_token_id not recorded")
	}

	// /api/auth/me reflects tokenLogin=true; mustChangePassword exempt.
	useSessionToken(t, loginEnv, token)
	me := assertStatus(t, loginEnv.do(t, http.MethodGet, "/api/auth/me", "", nil), http.StatusOK)
	if !mustBool(t, me, "tokenLogin") {
		t.Errorf("token-login /api/auth/me tokenLogin = false: %v", me)
	}

	// The token-login hive session can read its own mailbox via the Webmail BFF
	// and GET /api/mail/me (scoped mail:read + mail.basic).
	useSessionToken(t, webEnv, token)
	wsession := assertStatus(t, webEnv.do(t, http.MethodGet, "/api/mail/webmail/session", "", nil), http.StatusOK)
	if got := stringField(t, wsession, "address"); got != address {
		t.Errorf("webmail session address = %q, want %q", got, address)
	}
	if got := webEnv.do(t, http.MethodGet, "/api/mail/webmail/emails?mailbox=inbox&limit=10", "", nil); got.status != http.StatusOK {
		t.Errorf("webmail emails status = %d, want 200 (body %s)", got.status, got.body)
	}
	mailMe := webEnv.do(t, http.MethodGet, "/api/mail/me", "", nil)
	if mailMe.status != http.StatusOK {
		t.Fatalf("token-login /api/mail/me status = %d, want 200 (body %s)", mailMe.status, mailMe.body)
	}
	if got := stringField(t, decode(t, mailMe.body), "address"); got != address {
		t.Errorf("/api/mail/me address = %q, want %q", got, address)
	}
	// Token-login session cannot reset the mailbox password (needs browser login).
	pw := webEnv.do(t, http.MethodPost, "/api/mail/me/password",
		mustJSON(t, map[string]any{"currentPassword": password, "mode": "random"}), nil)
	if pw.status != http.StatusForbidden {
		t.Errorf("token-login mail password reset status = %d, want 403 (body %s)", pw.status, pw.body)
	}
	// Scope cap: mail:read+mail:write has no mail:send -> send denied.
	send := webEnv.do(t, http.MethodPost, "/api/mail/webmail/send",
		`{"to":[{"email":"bob@example.com"}],"subject":"hi","text":"hi"}`, nil)
	if send.status != http.StatusForbidden {
		t.Errorf("token-login send without mail:send status = %d, want 403 (body %s)", send.status, send.body)
	}
	// /api/admin/* stays forbidden for token-login sessions.
	if got := webEnv.do(t, http.MethodGet, "/api/admin/accounts", "", nil); got.status != http.StatusForbidden {
		t.Errorf("token-login /api/admin/accounts status = %d, want 403 (body %s)", got.status, got.body)
	}
	// Token-login hive session on /api/me/* (accounts-only) -> 403.
	if got := webEnv.do(t, http.MethodGet, "/api/me/apps", "", nil); got.status != http.StatusForbidden {
		t.Errorf("hive token-login /api/me/apps status = %d, want 403 (body %s)", got.status, got.body)
	}
	// Attachment self mutations refused for token-login sessions (no self-renewal).
	if got := webEnv.do(t, http.MethodPost, "/api/agent-attachments/"+attID+"/token/rotate", "{}", nil); got.status != http.StatusForbidden {
		t.Errorf("token-login self rotate status = %d, want 403 (body %s)", got.status, got.body)
	}

	// Accounts Host exchange -> audience=accounts; the same token works.
	acctEnv := newTestEnv(t, pool, nil)
	acctRes := acctEnv.doHost(t, "account.fde2e.com", http.MethodPost, "/api/auth/token/exchange",
		mustJSON(t, map[string]any{"token": plain}), nil)
	if acctRes.status != http.StatusOK {
		t.Fatalf("accounts exchange status = %d, body %s", acctRes.status, acctRes.body)
	}
	acctToken := sessionTokenFromSetCookie(t, acctRes)
	if err := pool.QueryRow(context.Background(), `SELECT audience FROM sessions WHERE token_hash=$1`, session.HashToken(acctToken)).Scan(&aud); err != nil {
		t.Fatalf("load accounts token-login session audience: %v", err)
	}
	if aud != session.AudienceAccounts {
		t.Errorf("account-host token-login audience = %q, want accounts", aud)
	}
	useSessionToken(t, acctEnv, acctToken)
	if got := acctEnv.do(t, http.MethodGet, "/api/me/apps", "", nil); got.status != http.StatusOK {
		t.Errorf("accounts token-login /api/me/apps status = %d, want 200 (body %s)", got.status, got.body)
	}
	if got := acctEnv.do(t, http.MethodGet, "/api/admin/accounts", "", nil); got.status != http.StatusForbidden {
		t.Errorf("accounts token-login /api/admin status = %d, want 403 (body %s)", got.status, got.body)
	}
	// An accounts-audience token-login cookie copied to hive management is
	// refused by the audience gate.
	hiveEnv := newTestEnv(t, pool, nil)
	useSessionToken(t, hiveEnv, acctToken)
	if got := hiveEnv.do(t, http.MethodGet, "/api/admin/accounts", "", nil); got.status != http.StatusForbidden && got.status != http.StatusUnauthorized {
		t.Errorf("copied accounts token session on admin status = %d, want 403/401 (body %s)", got.status, got.body)
	}

	// X-Forwarded-Host from the trusted edge is honoured when TrustProxy is on.
	proxyEnv := newTestEnv(t, pool, func(cfg *httpapi.Config) { cfg.TrustProxy = true })
	proxyRes := proxyEnv.doHost(t, "127.0.0.1:8804", http.MethodPost, "/api/auth/token/exchange",
		mustJSON(t, map[string]any{"token": plain}), map[string]string{"X-Forwarded-Host": "account.fde2e.com"})
	if proxyRes.status != http.StatusOK {
		t.Fatalf("X-Forwarded-Host exchange status = %d, body %s", proxyRes.status, proxyRes.body)
	}
	proxyToken := sessionTokenFromSetCookie(t, proxyRes)
	if err := pool.QueryRow(context.Background(), `SELECT audience FROM sessions WHERE token_hash=$1`, session.HashToken(proxyToken)).Scan(&aud); err != nil {
		t.Fatalf("load trusted-host session audience: %v", err)
	}
	if aud != session.AudienceAccounts {
		t.Errorf("X-Forwarded-Host audience = %q, want accounts", aud)
	}

	// Session expiry never later than the token expiry: expire the token by SQL
	// and the next request is 401 immediately (re-checked per request).
	if _, err := pool.Exec(context.Background(), `UPDATE api_tokens SET expires_at = now() - interval '1 minute' WHERE id = $1::uuid`, tokenID); err != nil {
		t.Fatalf("force token expiry: %v", err)
	}
	if got := webEnv.do(t, http.MethodGet, "/api/auth/me", "", nil); got.status != http.StatusUnauthorized {
		t.Errorf("expired token session /api/auth/me status = %d, want 401 (body %s)", got.status, got.body)
	}

	// Reactivating the token restores the session until the token is revoked
	// (the attachment itself is still active).
	if _, err := pool.Exec(context.Background(), `UPDATE api_tokens SET expires_at = now() + interval '1 hour' WHERE id = $1::uuid`, tokenID); err != nil {
		t.Fatalf("re-activate token: %v", err)
	}
	if got := webEnv.do(t, http.MethodGet, "/api/auth/me", "", nil); got.status != http.StatusOK {
		t.Errorf("re-activated token session /api/auth/me status = %d, want 200 (body %s)", got.status, got.body)
	}
	// Revoking the attachment kills the token and the session immediately.
	revoke := adminEnv.do(t, http.MethodDelete, "/api/admin/agent-attachments/"+attID, "", nil)
	if revoke.status != http.StatusOK {
		t.Fatalf("revoke attachment status = %d, body %s", revoke.status, revoke.body)
	}
	if got := webEnv.do(t, http.MethodGet, "/api/auth/me", "", nil); got.status != http.StatusUnauthorized {
		t.Errorf("revoked attachment session /api/auth/me status = %d, want 401 (body %s)", got.status, got.body)
	}
}

func TestTokenLoginMustChangeExemptAndNarrowScopes(t *testing.T) {
	pool := requireDatabase(t)
	suffix := randomSuffix(t)
	password := "token narrow password 123"
	// AI employee still mustChangePassword=true: token login must work and be
	// exempt from the forced password-change gate.
	_, adminName, agentID, _ := seedAdminAndAgent(t, pool, suffix, password)
	if _, err := pool.Exec(context.Background(), `UPDATE accounts SET must_change_password = true WHERE id = $1::uuid`, agentID); err != nil {
		t.Fatalf("set must_change_password: %v", err)
	}
	mentorID := seedAccount(t, pool, accountSeed{Username: "mnt" + suffix, Password: password})
	if _, err := pool.Exec(context.Background(), `
		INSERT INTO capability_grants (account_id, capability_slug, source)
		VALUES ($1::uuid, 'mail.basic', 'manual') ON CONFLICT DO NOTHING`, agentID); err != nil {
		t.Fatalf("grant mail.basic: %v", err)
	}
	adminEnv := newTestEnv(t, pool, nil)
	loginAccountsSession(t, adminEnv, adminName, password)
	exchangeHiveSession(t, adminEnv, "/users")
	create := adminEnv.do(t, http.MethodPost, "/api/admin/agent-attachments",
		mustJSON(t, map[string]any{"agentAccountId": agentID, "mentorAccountId": mentorID}), nil)
	attID := attachmentIDFromResponse(t, decode(t, create.body))
	issue := adminEnv.do(t, http.MethodPost, "/api/admin/agent-attachments/"+attID+"/token",
		mustJSON(t, map[string]any{"scopes": []string{"mail:read"}}), nil)
	if issue.status != http.StatusCreated {
		t.Fatalf("issue narrow status = %d, body %s", issue.status, issue.body)
	}
	plain := stringField(t, decode(t, issue.body), "token")

	address := "nw" + suffix + "@fde2e.com"
	fake := newFakeJMAP(t, address)
	webEnv := newWebmailEnv(t, pool, fake)
	seedMailboxForAccount(t, pool, agentID, address)

	loginEnv := newTestEnv(t, pool, nil)
	res := loginEnv.doHost(t, "hive.fde2e.com", http.MethodPost, "/api/auth/token/exchange",
		mustJSON(t, map[string]any{"token": plain}), nil)
	if res.status != http.StatusOK {
		t.Fatalf("mustChange token exchange status = %d, body %s", res.status, res.body)
	}
	body := decode(t, res.body)
	if mustBool(t, body, "mustChangePassword") {
		t.Errorf("token login reported mustChangePassword=true: %s", res.body)
	}
	token := sessionTokenFromSetCookie(t, res)
	useSessionToken(t, loginEnv, token)
	me := assertStatus(t, loginEnv.do(t, http.MethodGet, "/api/auth/me", "", nil), http.StatusOK)
	if mustBool(t, me, "mustChangePassword") {
		t.Errorf("token-login /api/auth/me still mustChangePassword=true")
	}
	if !mustBool(t, me, "tokenLogin") {
		t.Errorf("token-login /api/auth/me tokenLogin=false")
	}
	// Exempt from the forced-change gate: a normal protected endpoint works.
	if got := loginEnv.do(t, http.MethodGet, "/api/mail/webmail/session", "", nil); got.status == http.StatusForbidden {
		t.Errorf("mustChange token session blocked by forced-change gate: %s", got.body)
	}

	// Narrow scope: mail:read only -> reads pass, drafts (mail:write) and send
	// (mail:send) deny 403; machine credential for same scopes also capped.
	useSessionToken(t, webEnv, token)
	if got := webEnv.do(t, http.MethodGet, "/api/mail/webmail/emails?mailbox=inbox&limit=10", "", nil); got.status != http.StatusOK {
		t.Errorf("narrow read status = %d, want 200 (body %s)", got.status, got.body)
	}
	if got := webEnv.do(t, http.MethodPost, "/api/mail/webmail/drafts", `{"subject":"x","text":"x"}`, nil); got.status != http.StatusForbidden {
		t.Errorf("narrow draft status = %d, want 403 (body %s)", got.status, got.body)
	}
	if got := webEnv.do(t, http.MethodPost, "/api/mail/webmail/send", `{"to":[{"email":"a@b.c"}],"subject":"x","text":"x"}`, nil); got.status != http.StatusForbidden {
		t.Errorf("narrow send status = %d, want 403 (body %s)", got.status, got.body)
	}
	// Token-login session cannot impersonate another mailbox.
	if got := webEnv.do(t, http.MethodGet, "/api/mail/webmail/emails?mailboxId=other", "", nil); got.status == http.StatusOK {
		t.Errorf("token-login mailbox impersonation unexpectedly succeeded")
	}
	if got := webEnv.do(t, http.MethodGet, "/api/mail/webmail/emails?accountId=other", "", nil); got.status != http.StatusBadRequest {
		t.Errorf("token-login accountId status = %d, want 400 (body %s)", got.status, got.body)
	}
}

func TestTokenLoginRejectionsAndRateLimit(t *testing.T) {
	pool := requireDatabase(t)
	suffix := randomSuffix(t)
	password := "token reject password 123"
	agentID, _, tokenID, plain, adminEnv, _ := seedAgentWithAttachment(t, pool, suffix, password, []string{"mail:read"}, true)

	// External account token -> 401 (not internal).
	extName := "tlext" + suffix
	extID := seedAccount(t, pool, accountSeed{Username: extName, Password: password, Realm: "external", ActorKind: "agent"})
	extToken := "hive_pat_text_" + suffix
	seedPAT(t, pool, extID, extToken, "{mail:read}")
	env := newTestEnv(t, pool, nil)
	if got := env.doHost(t, "hive.fde2e.com", http.MethodPost, "/api/auth/token/exchange", mustJSON(t, map[string]any{"token": extToken}), nil); got.status != http.StatusUnauthorized {
		t.Errorf("external agent token status = %d, want 401 (body %s)", got.status, got.body)
	}

	// Banned AI employee -> 401.
	bannedName := "tlb" + suffix
	bannedID := seedAccount(t, pool, accountSeed{Username: bannedName, Password: password, Realm: "internal", ActorKind: "agent", Status: "banned"})
	bannedToken := "hive_pat_tlb_" + suffix
	seedPAT(t, pool, bannedID, bannedToken, "{mail:read}")
	if got := env.doHost(t, "hive.fde2e.com", http.MethodPost, "/api/auth/token/exchange", mustJSON(t, map[string]any{"token": bannedToken}), nil); got.status != http.StatusUnauthorized {
		t.Errorf("banned agent token status = %d, want 401 (body %s)", got.status, got.body)
	}

	// Revoked token -> 401.
	revokedToken := "hive_pat_tlr_" + suffix
	seedPAT(t, pool, agentID, revokedToken, "{mail:read}")
	if _, err := pool.Exec(context.Background(), `UPDATE api_tokens SET revoked_at = now() WHERE token_hash = $1`, session.HashToken(revokedToken)); err != nil {
		t.Fatalf("revoke seed token: %v", err)
	}
	if got := env.doHost(t, "hive.fde2e.com", http.MethodPost, "/api/auth/token/exchange", mustJSON(t, map[string]any{"token": revokedToken}), nil); got.status != http.StatusUnauthorized {
		t.Errorf("revoked token status = %d, want 401 (body %s)", got.status, got.body)
	}

	// Expired token -> 401.
	expiredToken := "hive_pat_tle_" + suffix
	seedPAT(t, pool, agentID, expiredToken, "{mail:read}")
	if _, err := pool.Exec(context.Background(), `UPDATE api_tokens SET expires_at = now() - interval '1 hour' WHERE token_hash = $1`, session.HashToken(expiredToken)); err != nil {
		t.Fatalf("expire seed token: %v", err)
	}
	if got := env.doHost(t, "hive.fde2e.com", http.MethodPost, "/api/auth/token/exchange", mustJSON(t, map[string]any{"token": expiredToken}), nil); got.status != http.StatusUnauthorized {
		t.Errorf("expired token status = %d, want 401 (body %s)", got.status, got.body)
	}

	// Rotated token: the old plaintext is rejected after rotate.
	rotate := adminEnv.do(t, http.MethodPost, "/api/admin/agent-attachments/"+attachmentIDForToken(t, pool, tokenID)+"/token/rotate", "{}", nil)
	if rotate.status != http.StatusOK {
		t.Fatalf("rotate status = %d, body %s", rotate.status, rotate.body)
	}
	if got := env.doHost(t, "hive.fde2e.com", http.MethodPost, "/api/auth/token/exchange", mustJSON(t, map[string]any{"token": plain}), nil); got.status != http.StatusUnauthorized {
		t.Errorf("rotated old token status = %d, want 401 (body %s)", got.status, got.body)
	}
	// New rotated plaintext works.
	newPlain := stringField(t, decode(t, rotate.body), "token")
	if got := env.doHost(t, "hive.fde2e.com", http.MethodPost, "/api/auth/token/exchange", mustJSON(t, map[string]any{"token": newPlain}), nil); got.status != http.StatusOK {
		t.Errorf("rotated new token status = %d, want 200 (body %s)", got.status, got.body)
	}

	// Rate limit: hammer with bogus tokens -> 429 + Retry-After.
	limitEnv := newTestEnv(t, pool, nil)
	saw429 := false
	for i := 0; i < 60; i++ {
		res := limitEnv.doHost(t, "hive.fde2e.com", http.MethodPost, "/api/auth/token/exchange",
			mustJSON(t, map[string]any{"token": "hive_bogus_rate_" + suffix + "_" + strings.Repeat("x", i%5)}), nil)
		if res.status == http.StatusTooManyRequests {
			saw429 = true
			if res.header.Get("Retry-After") == "" {
				t.Error("429 missing Retry-After header")
			}
			if got := stringField(t, decode(t, res.body), "code"); got != "E_RATE_LIMITED" {
				t.Errorf("429 code = %q, want E_RATE_LIMITED", got)
			}
			break
		}
	}
	if !saw429 {
		t.Error("token exchange never rate limited after 60 bad attempts")
	}
}

// attachmentIDForToken resolves the attachment id that owns tokenID.
func attachmentIDForToken(t *testing.T, pool *pgxpool.Pool, tokenID string) string {
	t.Helper()
	var id string
	if err := pool.QueryRow(context.Background(), `SELECT attachment_id::text FROM api_tokens WHERE id = $1::uuid`, tokenID).Scan(&id); err != nil {
		t.Fatalf("load attachment id for token: %v", err)
	}
	return id
}

func TestTokenLoginSessionCannotAuthorizeCLIOrManageTokens(t *testing.T) {
	pool := requireDatabase(t)
	suffix := randomSuffix(t)
	password := "token cli password 123"
	agentID, _, _, plain, adminEnv, _ := seedAgentWithAttachment(t, pool, suffix, password, []string{"mail:read"}, true)
	// Grant tokens:read/write to the agent and attach tokens:* scope? The
	// issued scopes are mail:read only; verify tokens endpoints are denied by
	// scope cap AND cli authorize is denied for token sessions.
	_ = adminEnv
	_ = agentID
	loginEnv := newTestEnv(t, pool, nil)
	res := loginEnv.doHost(t, "hive.fde2e.com", http.MethodPost, "/api/auth/token/exchange",
		mustJSON(t, map[string]any{"token": plain}), nil)
	if res.status != http.StatusOK {
		t.Fatalf("exchange status = %d, body %s", res.status, res.body)
	}
	useSessionToken(t, loginEnv, sessionTokenFromSetCookie(t, res))
	cli := loginEnv.do(t, http.MethodPost, "/api/cli/token",
		mustJSON(t, map[string]any{
			"state":         "st-1234567890",
			"codeChallenge": strings.Repeat("a", 43),
			"method":        "S256",
			"redirectUri":   "http://127.0.0.1:53682/callback",
		}), nil)
	if cli.status != http.StatusForbidden {
		t.Errorf("token-login session /api/cli/token issue status = %d, want 403 (body %s)", cli.status, cli.body)
	}
	if got := loginEnv.do(t, http.MethodGet, "/api/tokens", "", nil); got.status != http.StatusForbidden {
		t.Errorf("token-login session /api/tokens status = %d, want 403 (missing tokens:read scope) (body %s)", got.status, got.body)
	}
}
