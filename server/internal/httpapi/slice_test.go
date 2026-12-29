package httpapi_test

import (
	"context"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/jixoai/fde2e-hive/server/internal/httpapi"
	"github.com/jixoai/fde2e-hive/server/internal/session"
)

var sha256Hex = regexp.MustCompile(`^[0-9a-f]{64}$`)

// TestLoginMeLogoutLifecycle covers the happy path end to end: login stores
// only the token hash, /me renders the account, logout revokes the session.
func TestLoginMeLogoutLifecycle(t *testing.T) {
	pool := requireDatabase(t)
	env := newTestEnv(t, pool, nil)
	suffix := randomSuffix(t)
	username := "t" + suffix
	password := "lifecycle password 123"
	accountID := seedAccount(t, pool, accountSeed{Username: username, Password: password})

	res := env.login(t, username, password)
	if res.status != http.StatusOK {
		t.Fatalf("login status = %d, body %s", res.status, res.body)
	}
	body := decode(t, res.body)
	account, ok := body["account"].(map[string]any)
	if !ok {
		t.Fatalf("login body has no account object: %s", res.body)
	}
	if account["username"] != username {
		t.Errorf("account.username = %v, want %s", account["username"], username)
	}
	if account["mustChangePassword"] != false {
		t.Errorf("mustChangePassword = %v, want false", account["mustChangePassword"])
	}
	if account["roleLabel"] != "成员" {
		t.Errorf("roleLabel = %v, want 成员", account["roleLabel"])
	}
	if _, ok := account["technical"].(map[string]any); !ok {
		t.Errorf("account.technical missing: %s", res.body)
	}

	// Cookie attributes: HttpOnly + SameSite=Lax + Path=/ always; Secure is
	// deployment-dependent (this env mimics local http).
	setCookie := res.header.Get("Set-Cookie")
	for _, want := range []string{"hive_session=", "HttpOnly", "SameSite=Lax", "Path=/", "Max-Age="} {
		if !strings.Contains(setCookie, want) {
			t.Errorf("Set-Cookie %q missing %q", setCookie, want)
		}
	}

	cookies := env.client.Jar.Cookies(serverURL(t, env))
	var token string
	for _, c := range cookies {
		if c.Name == session.CookieName {
			token = c.Value
		}
	}
	if token == "" {
		t.Fatal("no session cookie in jar after login")
	}

	// The database must only ever contain the sha256 of the token.
	var storedHash, storedIP, storedUA string
	if err := pool.QueryRow(context.Background(),
		`SELECT token_hash, COALESCE(ip::text, ''), COALESCE(user_agent, '')
		   FROM sessions WHERE account_id = $1::uuid`, accountID,
	).Scan(&storedHash, &storedIP, &storedUA); err != nil {
		t.Fatalf("load stored session: %v", err)
	}
	if storedHash == token {
		t.Fatal("sessions.token_hash equals the plaintext token")
	}
	if !sha256Hex.MatchString(storedHash) {
		t.Errorf("token_hash = %q, want 64 lowercase hex chars", storedHash)
	}
	if want := session.HashToken(token); storedHash != want {
		t.Errorf("token_hash = %s, want sha256(token) = %s", storedHash, want)
	}
	if token == "" || strings.Contains(storedHash, token) {
		t.Error("stored hash leaks the token")
	}
	if !strings.HasPrefix(storedIP, "127.0.0.1") {
		t.Errorf("session ip = %q, want 127.0.0.1 (with or without /32)", storedIP)
	}
	if !strings.HasPrefix(storedUA, "hive-httpapi-test/") {
		t.Errorf("session user_agent = %q, want the request UA", storedUA)
	}

	// login.ok audit fact exists with the actor snapshot.
	var auditCount int
	if err := pool.QueryRow(context.Background(),
		`SELECT count(*) FROM audit_events WHERE account_id = $1::uuid AND event_type = 'login.ok'`, accountID,
	).Scan(&auditCount); err != nil {
		t.Fatalf("count login.ok audits: %v", err)
	}
	if auditCount != 1 {
		t.Errorf("login.ok audit rows = %d, want 1", auditCount)
	}
	var actor, summary, severity, auditIP string
	if err := pool.QueryRow(context.Background(),
		`SELECT actor_name, summary, severity, COALESCE(ip::text, '') FROM audit_events
		  WHERE account_id = $1::uuid AND event_type = 'login.ok'`, accountID,
	).Scan(&actor, &summary, &severity, &auditIP); err != nil {
		t.Fatalf("load login.ok audit: %v", err)
	}
	if actor != username || summary != "登录成功" || severity != "info" || !strings.HasPrefix(auditIP, "127.0.0.1") {
		t.Errorf("login.ok audit = {%q %q %q %q}, want {%q 登录成功 info 127.0.0.1}", actor, summary, severity, auditIP, username)
	}

	// /me renders the snapshot and an empty (not null) capability list.
	me := env.do(t, http.MethodGet, "/api/auth/me", "", nil)
	if me.status != http.StatusOK {
		t.Fatalf("me status = %d, body %s", me.status, me.body)
	}
	meBody := decode(t, me.body)
	if _, ok := meBody["capabilities"].([]any); !ok {
		t.Errorf("me capabilities is not an array: %s", me.body)
	}
	meAccount := meBody["account"].(map[string]any)
	if meAccount["id"] != accountID {
		t.Errorf("me account.id = %v, want %s", meAccount["id"], accountID)
	}

	// Logout deletes the session and audits the fact.
	out := env.do(t, http.MethodPost, "/api/auth/logout", "", nil)
	if out.status != http.StatusOK {
		t.Fatalf("logout status = %d, body %s", out.status, out.body)
	}
	if clear := out.header.Get("Set-Cookie"); !strings.Contains(clear, "Max-Age=0") {
		t.Errorf("logout Set-Cookie = %q, want Max-Age=0", clear)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM sessions WHERE account_id = $1::uuid`, accountID); n != 0 {
		t.Errorf("sessions after logout = %d, want 0", n)
	}
	var logoutCount int
	if err := pool.QueryRow(context.Background(),
		`SELECT count(*) FROM audit_events WHERE account_id = $1::uuid AND event_type = 'logout'`, accountID,
	).Scan(&logoutCount); err != nil {
		t.Fatalf("count logout audits: %v", err)
	}
	if logoutCount != 1 {
		t.Errorf("logout audit rows = %d, want 1", logoutCount)
	}

	// The revoked session is useless immediately.
	after := env.do(t, http.MethodGet, "/api/auth/me", "", nil)
	if after.status != http.StatusUnauthorized {
		t.Errorf("me after logout status = %d, want 401", after.status)
	}
	if code := decode(t, after.body)["code"]; code != string(apierrCodeUnauthenticated) {
		t.Errorf("me after logout code = %v, want E_UNAUTHENTICATED", code)
	}

	// Logout is idempotent.
	again := env.do(t, http.MethodPost, "/api/auth/logout", "", nil)
	if again.status != http.StatusOK {
		t.Errorf("second logout status = %d, want 200", again.status)
	}
}

const apierrCodeUnauthenticated = "E_UNAUTHENTICATED"

// TestLoginFailureIsUniformAndAudited covers wrong password, unknown user and
// malformed input: one contract, one audit trail, no sessions.
func TestLoginFailureIsUniformAndAudited(t *testing.T) {
	pool := requireDatabase(t)
	env := newTestEnv(t, pool, nil)
	suffix := randomSuffix(t)
	username := "f" + suffix
	password := "failure password 123"
	accountID := seedAccount(t, pool, accountSeed{Username: username, Password: password})

	// Wrong password.
	wrong := env.login(t, username, "definitely not the password")
	if wrong.status != http.StatusUnauthorized {
		t.Fatalf("wrong password status = %d, body %s", wrong.status, wrong.body)
	}
	wrongBody := decode(t, wrong.body)
	if wrongBody["code"] != "E_INVALID_CREDENTIALS" || wrongBody["message"] != "用户名或密码错误" {
		t.Errorf("wrong password body = %s", wrong.body)
	}
	if wrong.header.Get("Set-Cookie") != "" {
		t.Errorf("failed login must not set a cookie: %q", wrong.header.Get("Set-Cookie"))
	}

	// Unknown username gets the identical body (no account enumeration).
	unknown := env.login(t, "n"+suffix, password)
	if unknown.status != http.StatusUnauthorized {
		t.Fatalf("unknown user status = %d, body %s", unknown.status, unknown.body)
	}
	if unknownBody := decode(t, unknown.body); unknownBody["code"] != wrongBody["code"] || unknownBody["message"] != wrongBody["message"] {
		t.Errorf("unknown-user body differs: %s vs %s", unknown.body, wrong.body)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, _ = pool.Exec(ctx, `DELETE FROM audit_events WHERE actor_name = $1`, "n"+suffix)
	})

	// Sessions were never created.
	if n := countRows(t, pool, `SELECT count(*) FROM sessions WHERE account_id = $1::uuid`, accountID); n != 0 {
		t.Errorf("sessions after failed logins = %d, want 0", n)
	}

	// Every failure is audited with a human summary and a reason. The
	// wrong-password attempt is attached to the account; the unknown username
	// only exists as an actor snapshot (no account row).
	var summary, severity, reason string
	if err := pool.QueryRow(context.Background(),
		`SELECT summary, severity, meta->>'reason' FROM audit_events
		  WHERE account_id = $1::uuid AND event_type = 'login.fail'`, accountID,
	).Scan(&summary, &severity, &reason); err != nil {
		t.Fatalf("load login.fail audit: %v", err)
	}
	if summary != "登录失败：用户名或密码错误" || severity != "warning" || reason != "invalid_credentials" {
		t.Errorf("login.fail row = {%q %q %q}, want human summary + warning + invalid_credentials", summary, severity, reason)
	}
	var unknownRows int
	if err := pool.QueryRow(context.Background(),
		`SELECT count(*) FROM audit_events
		  WHERE actor_name = $1 AND event_type = 'login.fail' AND meta->>'reason' = 'invalid_credentials'`,
		"n"+suffix,
	).Scan(&unknownRows); err != nil {
		t.Fatalf("count unknown-user login.fail audits: %v", err)
	}
	if unknownRows != 1 {
		t.Errorf("unknown-user login.fail rows = %d, want 1", unknownRows)
	}

	// Body validation flows through the same error contract.
	invalid := env.do(t, http.MethodPost, "/api/auth/login", `{}`, nil)
	if invalid.status != http.StatusUnprocessableEntity {
		t.Fatalf("invalid body status = %d, want 422 (body %s)", invalid.status, invalid.body)
	}
	invalidBody := decode(t, invalid.body)
	if invalidBody["code"] != "E_VALIDATION" {
		t.Errorf("invalid body code = %v, want E_VALIDATION", invalidBody["code"])
	}
	technical, _ := invalidBody["technical"].(map[string]any)
	details, _ := technical["details"].([]any)
	if len(details) == 0 {
		t.Errorf("invalid body technical.details missing: %s", invalid.body)
	}
}

// TestLoginBannedAccountRejected covers banned accounts at login and for
// surviving sessions (session middleware ban guard).
func TestLoginBannedAccountRejected(t *testing.T) {
	pool := requireDatabase(t)
	env := newTestEnv(t, pool, nil)
	suffix := randomSuffix(t)

	bannedUser := "b" + suffix
	password := "banned password 123"
	bannedID := seedAccount(t, pool, accountSeed{Username: bannedUser, Password: password, Status: "banned"})

	res := env.login(t, bannedUser, password)
	if res.status != http.StatusUnauthorized {
		t.Fatalf("banned login status = %d, want 401 (body %s)", res.status, res.body)
	}
	if code := decode(t, res.body)["code"]; code != "E_INVALID_CREDENTIALS" {
		t.Errorf("banned login code = %v, want E_INVALID_CREDENTIALS", code)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM sessions WHERE account_id = $1::uuid`, bannedID); n != 0 {
		t.Errorf("sessions for banned account = %d, want 0", n)
	}
	var reason string
	if err := pool.QueryRow(context.Background(),
		`SELECT meta->>'reason' FROM audit_events WHERE account_id = $1::uuid AND event_type='login.fail'`, bannedID,
	).Scan(&reason); err != nil {
		t.Fatalf("load banned login.fail: %v", err)
	}
	if reason != "banned" {
		t.Errorf("banned login.fail reason = %q, want banned", reason)
	}

	// A session that survived the ban is refused by the middleware.
	activeUser := "a" + suffix
	activeID := seedAccount(t, pool, accountSeed{Username: activeUser, Password: password})
	loginOK(t, env, activeUser, password)
	if _, err := pool.Exec(context.Background(),
		`UPDATE accounts SET status = 'banned' WHERE id = $1::uuid`, activeID); err != nil {
		t.Fatalf("ban active account: %v", err)
	}
	me := env.do(t, http.MethodGet, "/api/auth/me", "", nil)
	if me.status != http.StatusUnauthorized {
		t.Fatalf("banned session me status = %d, want 401 (body %s)", me.status, me.body)
	}
	if code := decode(t, me.body)["code"]; code != "E_ACCOUNT_BANNED" {
		t.Errorf("banned session me code = %v, want E_ACCOUNT_BANNED", code)
	}
	overview := env.do(t, http.MethodGet, "/api/overview", "", nil)
	if overview.status != http.StatusUnauthorized {
		t.Errorf("banned session overview status = %d, want 401", overview.status)
	}
}

// TestMustChangePasswordGate covers the initial-password invariants: the flag
// is reported, business endpoints are blocked, me/logout stay reachable, and
// an expired initial credential cannot log in at all.
func TestMustChangePasswordGate(t *testing.T) {
	pool := requireDatabase(t)
	env := newTestEnv(t, pool, nil)
	suffix := randomSuffix(t)
	username := "c" + suffix
	password := "change password 123"
	seedAccount(t, pool, accountSeed{Username: username, Password: password, MustChangePassword: true})

	body := loginOK(t, env, username, password)
	if body["mustChangePassword"] != true {
		t.Errorf("login mustChangePassword = %v, want true", body["mustChangePassword"])
	}

	me := env.do(t, http.MethodGet, "/api/auth/me", "", nil)
	if me.status != http.StatusOK {
		t.Fatalf("me (must change) status = %d, want 200", me.status)
	}
	if decode(t, me.body)["mustChangePassword"] != true {
		t.Errorf("me mustChangePassword = %v, want true", me.body)
	}

	overview := env.do(t, http.MethodGet, "/api/overview", "", nil)
	if overview.status != http.StatusForbidden {
		t.Fatalf("overview (must change) status = %d, want 403 (body %s)", overview.status, overview.body)
	}
	if code := decode(t, overview.body)["code"]; code != "E_PASSWORD_CHANGE_REQUIRED" {
		t.Errorf("overview code = %v, want E_PASSWORD_CHANGE_REQUIRED", code)
	}

	logout := env.do(t, http.MethodPost, "/api/auth/logout", "", nil)
	if logout.status != http.StatusOK {
		t.Errorf("logout (must change) status = %d, want 200", logout.status)
	}

	// Expired initial credential: login is rejected and audited.
	expiredUser := "x" + suffix
	past := time.Now().Add(-2 * time.Hour)
	expiredID := seedAccount(t, pool, accountSeed{
		Username: expiredUser, Password: password, MustChangePassword: true, CredentialExpiresAt: &past,
	})
	res := env.login(t, expiredUser, password)
	if res.status != http.StatusForbidden {
		t.Fatalf("expired credential login status = %d, want 403 (body %s)", res.status, res.body)
	}
	if code := decode(t, res.body)["code"]; code != "E_INITIAL_PASSWORD_EXPIRED" {
		t.Errorf("expired login code = %v, want E_INITIAL_PASSWORD_EXPIRED", code)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM sessions WHERE account_id = $1::uuid`, expiredID); n != 0 {
		t.Errorf("sessions for expired credential = %d, want 0", n)
	}
	var reason string
	if err := pool.QueryRow(context.Background(),
		`SELECT meta->>'reason' FROM audit_events WHERE account_id = $1::uuid AND event_type='login.fail'`, expiredID,
	).Scan(&reason); err != nil {
		t.Fatalf("load expired login.fail: %v", err)
	}
	if reason != "initial_password_expired" {
		t.Errorf("expired login.fail reason = %q, want initial_password_expired", reason)
	}
}

// TestAuditFailClosed injects audit-write failures and proves that the login
// transaction rolls back: 5xx response, no session, no partial facts.
func TestAuditFailClosed(t *testing.T) {
	pool := requireDatabase(t)
	env := newTestEnv(t, pool, nil)
	suffix := randomSuffix(t)
	username := "g" + suffix
	password := "fail closed password 123"
	accountID := seedAccount(t, pool, accountSeed{Username: username, Password: password})

	fn := "test_fail_audit_" + suffix
	trigger := "test_fail_audit_" + suffix
	createTrigger := func(eventType string) {
		t.Helper()
		_, err := pool.Exec(context.Background(), fmt.Sprintf(`
			CREATE OR REPLACE FUNCTION %s() RETURNS trigger LANGUAGE plpgsql AS $fn$
			BEGIN
			  IF NEW.event_type = '%s' THEN RAISE EXCEPTION 'injected audit failure'; END IF;
			  RETURN NEW;
			END $fn$;
			CREATE TRIGGER %s BEFORE INSERT ON audit_events
			FOR EACH ROW EXECUTE FUNCTION %s();`, fn, eventType, trigger, fn))
		if err != nil {
			t.Fatalf("create audit failure trigger: %v", err)
		}
	}
	dropTrigger := func() {
		t.Helper()
		_, err := pool.Exec(context.Background(),
			fmt.Sprintf(`DROP TRIGGER IF EXISTS %s ON audit_events; DROP FUNCTION IF EXISTS %s();`, trigger, fn))
		if err != nil {
			t.Fatalf("drop audit failure trigger: %v", err)
		}
	}
	t.Cleanup(dropTrigger)

	// login.ok audit fails -> the session insert must roll back.
	createTrigger("login.ok")
	res := env.login(t, username, password)
	if res.status != http.StatusInternalServerError {
		t.Fatalf("login with failing login.ok audit status = %d, want 500 (body %s)", res.status, res.body)
	}
	if code := decode(t, res.body)["code"]; code != "E_INTERNAL" {
		t.Errorf("login fail-closed code = %v, want E_INTERNAL", code)
	}
	if res.header.Get("Set-Cookie") != "" {
		t.Errorf("fail-closed login must not set a cookie: %q", res.header.Get("Set-Cookie"))
	}
	if n := countRows(t, pool, `SELECT count(*) FROM sessions WHERE account_id = $1::uuid`, accountID); n != 0 {
		t.Errorf("sessions after audit failure = %d, want 0", n)
	}
	if n := countRows(t, pool,
		`SELECT count(*) FROM audit_events WHERE account_id = $1::uuid AND event_type = 'login.ok'`, accountID); n != 0 {
		t.Errorf("login.ok rows after injected failure = %d, want 0", n)
	}
	dropTrigger()

	// A failing login.fail audit turns the 401 into a 5xx: failures are never
	// silently unaudited.
	createTrigger("login.fail")
	failed := env.login(t, username, "wrong password for the fail-closed test")
	if failed.status != http.StatusInternalServerError {
		t.Fatalf("login with failing login.fail audit status = %d, want 500 (body %s)", failed.status, failed.body)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM sessions WHERE account_id = $1::uuid`, accountID); n != 0 {
		t.Errorf("sessions after login.fail audit failure = %d, want 0", n)
	}
}

// TestMeCapabilitiesEffectiveSet covers own grants, parent inheritance, own
// shadowing and expiry-derived effectiveness.
func TestMeCapabilitiesEffectiveSet(t *testing.T) {
	pool := requireDatabase(t)
	env := newTestEnv(t, pool, nil)
	suffix := randomSuffix(t)
	password := "capability password 123"

	parentID := seedAccount(t, pool, accountSeed{Username: "p" + suffix, Password: password, Realm: "external"})
	subID := seedAccount(t, pool, accountSeed{
		Username: "s" + suffix, Password: password, Realm: "external",
	})
	var orgID string
	orgTx, txErr := pool.Begin(context.Background())
	if txErr != nil {
		t.Fatalf("begin org tx: %v", txErr)
	}
	if err := orgTx.QueryRow(context.Background(),
		`INSERT INTO orgs (name, owner_account_id) VALUES ($1, $2::uuid) RETURNING id::text`,
		"Org "+suffix, parentID).Scan(&orgID); err != nil {
		_ = orgTx.Rollback(context.Background())
		t.Fatalf("insert org: %v", err)
	}
	if _, err := orgTx.Exec(context.Background(),
		`INSERT INTO org_members (org_id, account_id, role) VALUES ($1::uuid, $2::uuid, 'owner'), ($1::uuid, $3::uuid, 'member')`,
		orgID, parentID, subID); err != nil {
		_ = orgTx.Rollback(context.Background())
		t.Fatalf("insert org members: %v", err)
	}
	if err := orgTx.Commit(context.Background()); err != nil {
		t.Fatalf("commit org: %v", err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM orgs WHERE id = $1::text::uuid`, orgID)
	})

	base := "test.a" + suffix
	chat := base + ".chat"
	files := base + ".files"
	keep := base + ".keep"
	own := base + ".own"
	for _, slug := range []string{chat, files, keep, own} {
		seedCapabilityDefinition(t, pool, slug, "能力 "+slug, "test")
	}

	// Organization holds chat/files/keep permanently.
	for _, slug := range []string{chat, files, keep} {
		if _, err := pool.Exec(context.Background(),
			`INSERT INTO org_capability_grants (org_id, capability_slug, source) VALUES ($1::uuid, $2, 'manual')`,
			orgID, slug); err != nil {
			t.Fatalf("grant org capability %s: %v", slug, err)
		}
	}
	// Member: files expired (org must keep working), keep valid (shadows the
	// org row), own extra grant.
	past := time.Now().Add(-time.Hour)
	future := time.Now().Add(24 * time.Hour)
	grantCapability(t, pool, subID, files, &past)
	grantCapability(t, pool, subID, keep, &future)
	grantCapability(t, pool, subID, own, nil)

	// Owner's own set is empty (org grants are inherited, not owned).
	if res := env.loginAs(t, "p"+suffix, password, "user"); res.status != http.StatusOK {
		t.Fatalf("owner login status = %d, body %s", res.status, res.body)
	}
	parentMe := env.do(t, http.MethodGet, "/api/auth/me", "", nil)
	if parentMe.status != http.StatusOK {
		t.Fatalf("parent me status = %d, body %s", parentMe.status, parentMe.body)
	}
	if got := capabilitySlugs(t, parentMe.body); len(got) != 3 {
		t.Errorf("owner effective capabilities = %v, want 3 inherited org grants", got)
	}

	if res := env.loginAs(t, "s"+suffix, password, "user"); res.status != http.StatusOK {
		t.Fatalf("member login status = %d, body %s", res.status, res.body)
	}
	me := env.do(t, http.MethodGet, "/api/auth/me", "", nil)
	if me.status != http.StatusOK {
		t.Fatalf("sub me status = %d, body %s", me.status, me.body)
	}
	caps := map[string]map[string]any{}
	for _, raw := range decode(t, me.body)["capabilities"].([]any) {
		entry := raw.(map[string]any)
		caps[entry["slug"].(string)] = entry
	}
	if len(caps) != 4 {
		t.Fatalf("sub capabilities = %v, want 4 entries", caps)
	}
	if caps[chat]["inherited"] != true {
		t.Errorf("chat inherited = %v, want true", caps[chat]["inherited"])
	}
	if caps[files]["inherited"] != true {
		t.Errorf("files inherited = %v, want true (expired own grant must not shadow the parent)", caps[files]["inherited"])
	}
	if caps[keep]["inherited"] != false {
		t.Errorf("keep inherited = %v, want false (own grant shadows parent)", caps[keep]["inherited"])
	}
	if caps[own]["inherited"] != false {
		t.Errorf("own inherited = %v, want false", caps[own]["inherited"])
	}
	if _, ok := caps[keep]["expiresAt"].(string); !ok {
		t.Errorf("keep.expiresAt missing, want the own grant expiry: %v", caps[keep])
	}
	if _, hasExpiry := caps[own]["expiresAt"]; hasExpiry {
		t.Errorf("own.expiresAt should be omitted for a permanent grant: %v", caps[own])
	}
}

func capabilitySlugs(t *testing.T, body []byte) []string {
	t.Helper()
	raw, ok := decode(t, body)["capabilities"].([]any)
	if !ok {
		t.Fatalf("capabilities missing: %s", body)
	}
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		out = append(out, item.(map[string]any)["slug"].(string))
	}
	return out
}

// TestOverviewAggregationShape covers the BFF aggregation: counters, renderable
// metrics and the five newest human-readable audit facts in one response.
func TestOverviewAggregationShape(t *testing.T) {
	pool := requireDatabase(t)
	env := newTestEnv(t, pool, nil)
	suffix := randomSuffix(t)
	username := "o" + suffix
	password := "overview password 123"
	accountID := seedAccount(t, pool, accountSeed{Username: username, Password: password})
	ctx := context.Background()

	// Resources: 2 active proxy endpoints + 1 active tunnel endpoint + 1 revoked
	// tunnel; 2 usable tokens + 1 expired + 1 revoked.
	for i := 1; i <= 2; i++ {
		if _, err := pool.Exec(ctx, `
			INSERT INTO tunnel_endpoints (account_id, label, fqdn, mode, protocol, target_url)
			VALUES ($1::uuid, $2, $3, 'proxy', 'https', 'https://example.com')`,
			accountID, fmt.Sprintf("d%d-%s", i, suffix), fmt.Sprintf("d%d-%s.example.test", i, suffix)); err != nil {
			t.Fatalf("insert active proxy endpoint: %v", err)
		}
	}
	tunnelHash := session.HashToken("tunnel-" + suffix)
	if _, err := pool.Exec(ctx, `
		INSERT INTO tunnel_endpoints (account_id, label, fqdn, mode, protocol, target_host, target_port, token_hash, expires_at)
		VALUES ($1::uuid, $2, $3, 'tunnel', 'http', '127.0.0.1', 8080, $4, now() + interval '24 hours')`,
		accountID, "live-"+suffix, "live-"+suffix+".example.test", tunnelHash); err != nil {
		t.Fatalf("insert active tunnel endpoint: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO tunnel_endpoints (account_id, label, fqdn, mode, protocol, target_host, target_port, token_hash, status, expires_at, revoked_at)
		VALUES ($1::uuid, $2, $3, 'tunnel', 'http', '127.0.0.1', 8080, $4, 'revoked', now() + interval '24 hours', now())`,
		accountID, "revoked-"+suffix, "revoked-"+suffix+".example.test", session.HashToken("revoked-"+suffix)); err != nil {
		t.Fatalf("insert revoked tunnel endpoint: %v", err)
	}
	tokenScopes := "{chat.basic}"
	if _, err := pool.Exec(ctx, `
		INSERT INTO api_tokens (account_id, name, prefix, token_hash, scopes)
		VALUES ($1::uuid, $2, $3, $4, $5::text[])`,
		accountID, "token-a-"+suffix, "hvt_"+suffix[:8], session.HashToken("token-a-"+suffix), tokenScopes); err != nil {
		t.Fatalf("insert active token: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO api_tokens (account_id, name, prefix, token_hash, scopes)
		VALUES ($1::uuid, $2, $3, $4, $5::text[])`,
		accountID, "token-b-"+suffix, "hvb_"+suffix[:8], session.HashToken("token-b-"+suffix), tokenScopes); err != nil {
		t.Fatalf("insert second active token: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO api_tokens (account_id, name, prefix, token_hash, scopes, expires_at)
		VALUES ($1::uuid, $2, $3, $4, $5::text[], now() - interval '1 hour')`,
		accountID, "token-expired-"+suffix, "hve_"+suffix[:8], session.HashToken("token-expired-"+suffix), tokenScopes); err != nil {
		t.Fatalf("insert expired token: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO api_tokens (account_id, name, prefix, token_hash, scopes, revoked_at)
		VALUES ($1::uuid, $2, $3, $4, $5::text[], now())`,
		accountID, "token-revoked-"+suffix, "hvr_"+suffix[:8], session.HashToken("token-revoked-"+suffix), tokenScopes); err != nil {
		t.Fatalf("insert revoked token: %v", err)
	}

	capability := "test.a" + suffix + ".overview"
	seedCapabilityDefinition(t, pool, capability, "总览能力", "test")
	grantCapability(t, pool, accountID, capability, nil)

	// 7 extra audit facts, newest 1 minute ago, oldest 7 minutes ago.
	if _, err := pool.Exec(ctx, `
		INSERT INTO audit_events (account_id, actor_name, event_type, summary, severity, created_at)
		SELECT $1::uuid, 'overview-test', 'test.' || $2 || '.' || g, '测试事件 ' || g, 'info',
		       now() - (g || ' minutes')::interval
		FROM generate_series(1, 7) g`, accountID, suffix); err != nil {
		t.Fatalf("insert overview audit events: %v", err)
	}

	loginOK(t, env, username, password)
	res := env.do(t, http.MethodGet, "/api/overview", "", nil)
	if res.status != http.StatusOK {
		t.Fatalf("overview status = %d, body %s", res.status, res.body)
	}
	body := decode(t, res.body)

	summary := body["summary"].(map[string]any)
	wantCounts := map[string]float64{
		"proxyTunnelsActive":  2,
		"clientTunnelsActive": 1,
		"tokensActive":        2,
		"capabilitiesCount":   1,
	}
	for key, want := range wantCounts {
		if got := summary[key].(float64); got != want {
			t.Errorf("summary.%s = %v, want %v", key, got, want)
		}
	}

	metrics := body["metrics"].([]any)
	if len(metrics) != 4 {
		t.Fatalf("metrics length = %d, want 4", len(metrics))
	}
	wantMetrics := map[string]float64{"proxy-tunnels": 2, "client-tunnels": 1, "tokens": 2, "capabilities": 1}
	for _, raw := range metrics {
		metric := raw.(map[string]any)
		key := metric["key"].(string)
		if got := metric["value"].(float64); got != wantMetrics[key] {
			t.Errorf("metric %s value = %v, want %v", key, got, wantMetrics[key])
		}
		if metric["label"] == "" || metric["description"] == "" || metric["href"] == "" {
			t.Errorf("metric %s is missing renderable fields: %v", key, metric)
		}
	}

	activity := body["recentActivity"].([]any)
	if len(activity) != 5 {
		t.Fatalf("recentActivity length = %d, want 5", len(activity))
	}
	first := activity[0].(map[string]any)
	if first["type"] != "login.ok" || first["typeLabel"] != "登录成功" || first["summary"] != "登录成功" {
		t.Errorf("recentActivity[0] = %v, want the login.ok human fact", first)
	}
	second := activity[1].(map[string]any)
	if second["type"] != "test."+suffix+".1" {
		t.Errorf("recentActivity[1].type = %v, want test.%s.1", second["type"], suffix)
	}
	for _, raw := range activity {
		item := raw.(map[string]any)
		if item["relativeTime"] == "" || item["severityLabel"] == "" || item["actorName"] == "" {
			t.Errorf("activity item missing renderable fields: %v", item)
		}
		if _, ok := item["technical"].(map[string]any); !ok {
			t.Errorf("activity item missing technical object: %v", item)
		}
	}
	for _, raw := range activity {
		if raw.(map[string]any)["type"] == "test."+suffix+".7" {
			t.Error("recentActivity leaked the 7th (oldest) event")
		}
	}

	technical := body["technical"].(map[string]any)
	counts := technical["counts"].(map[string]any)
	if counts["proxyTunnelsActive"].(float64) != 2 {
		t.Errorf("technical.counts.proxyTunnelsActive = %v, want 2", counts["proxyTunnelsActive"])
	}
	if _, ok := technical["generatedAt"].(string); !ok {
		t.Errorf("technical.generatedAt missing: %v", technical)
	}

	account := body["account"].(map[string]any)
	if account["username"] != username {
		t.Errorf("overview account.username = %v, want %s", account["username"], username)
	}
}

// TestSessionCookieSecureAttribute proves the Secure flag follows the
// deployment configuration (accounts spec: httpOnly/SameSite=Lax/Secure, with
// plain http allowed in local development only).
func TestSessionCookieSecureAttribute(t *testing.T) {
	pool := requireDatabase(t)
	env := newTestEnv(t, pool, func(cfg *httpapi.Config) { cfg.CookieSecure = true })
	suffix := randomSuffix(t)
	username := "k" + suffix
	password := "secure cookie password 123"
	seedAccount(t, pool, accountSeed{Username: username, Password: password})

	res := env.login(t, username, password)
	if res.status != http.StatusOK {
		t.Fatalf("login status = %d, body %s", res.status, res.body)
	}
	setCookie := res.header.Get("Set-Cookie")
	if !strings.Contains(setCookie, "Secure") {
		t.Errorf("Set-Cookie %q missing Secure", setCookie)
	}
}
