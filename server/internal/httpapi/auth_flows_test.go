package httpapi_test

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jixoai/fde2e-hive/server/internal/auth"
	"github.com/jixoai/fde2e-hive/server/internal/session"
)

// ---------------------------------------------------------------------------
// helpers
// ---------------------------------------------------------------------------

// useRegistrationMode pins the global registration policy for one test and
// restores the previous value when the test ends.
func useRegistrationMode(t *testing.T, pool *pgxpool.Pool, mode string) {
	t.Helper()
	ctx := context.Background()
	var previous string
	if err := pool.QueryRow(ctx,
		`SELECT value #>> '{}' FROM settings WHERE key = 'auth.registration_mode'`).Scan(&previous); err != nil {
		t.Fatalf("read registration mode: %v", err)
	}
	if _, err := pool.Exec(ctx,
		`UPDATE settings SET value = to_jsonb($1::text), updated_at = now() WHERE key = 'auth.registration_mode'`,
		mode); err != nil {
		t.Fatalf("set registration mode %q: %v", mode, err)
	}
	t.Cleanup(func() {
		restoreCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if _, err := pool.Exec(restoreCtx,
			`UPDATE settings SET value = to_jsonb($1::text), updated_at = now() WHERE key = 'auth.registration_mode'`,
			previous); err != nil {
			t.Logf("restore registration mode %q: %v", previous, err)
		}
	})
}

func registerOpenRequest(t *testing.T, env *testEnv, username, password string) httpResult {
	t.Helper()
	return env.do(t, http.MethodPost, "/api/auth/register/open",
		fmt.Sprintf(`{"username":%q,"password":%q}`, username, password), nil)
}

func registerInviteRequest(t *testing.T, env *testEnv, username, password, inviteCode string) httpResult {
	t.Helper()
	return env.do(t, http.MethodPost, "/api/auth/register/invite",
		fmt.Sprintf(`{"username":%q,"password":%q,"inviteCode":%q}`, username, password, inviteCode), nil)
}

type inviteSeed struct {
	Code       string
	MaxUses    int
	UsedCount  int
	GrantSlugs []string
	ExpiresAt  *time.Time
}

func seedInvite(t *testing.T, pool *pgxpool.Pool, seed inviteSeed) string {
	t.Helper()
	if seed.MaxUses == 0 {
		seed.MaxUses = 1
	}
	hint := seed.Code
	if len(hint) > 16 {
		hint = hint[len(hint)-16:]
	}
	if seed.GrantSlugs == nil {
		seed.GrantSlugs = []string{}
	}
	var expires any
	if seed.ExpiresAt != nil {
		expires = *seed.ExpiresAt
	}
	var id string
	if err := pool.QueryRow(context.Background(), `
		INSERT INTO invite_registrations (code_hash, code_hint, max_uses, used_count, grant_slugs, expires_at, realm)
		VALUES ($1, $2, $3, $4, $5, $6, 'external')
		RETURNING id::text`,
		session.HashToken(seed.Code), hint, seed.MaxUses, seed.UsedCount, seed.GrantSlugs, expires,
	).Scan(&id); err != nil {
		t.Fatalf("insert invite %s: %v", seed.Code, err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if _, err := pool.Exec(ctx, `DELETE FROM invite_registrations WHERE id = $1::uuid`, id); err != nil {
			t.Logf("cleanup invite %s: %v", id, err)
		}
	})
	return id
}

// inviteCode builds a code that normalization leaves untouched (uppercase,
// dash separated, no whitespace/underscore), so sha256(code) is the stored
// hash.
func inviteCode(suffix string) string {
	return "HIVE-TEST-" + strings.ToUpper(suffix)
}

func bodyAccount(t *testing.T, body []byte) map[string]any {
	t.Helper()
	account, ok := decode(t, body)["account"].(map[string]any)
	if !ok {
		t.Fatalf("response has no account object: %s", body)
	}
	return account
}

func lastAuditReason(t *testing.T, pool *pgxpool.Pool, eventType string, since time.Time) string {
	t.Helper()
	var reason string
	if err := pool.QueryRow(context.Background(), `
		SELECT COALESCE(meta->>'reason', '')
		  FROM audit_events
		 WHERE event_type = $1 AND created_at >= $2
		 ORDER BY created_at DESC
		 LIMIT 1`, eventType, since).Scan(&reason); err != nil {
		t.Fatalf("load %s audit reason: %v", eventType, err)
	}
	return reason
}

// ---------------------------------------------------------------------------
// GET /api/auth/registration-policy
// ---------------------------------------------------------------------------

func TestAuthFlowsRegistrationPolicy(t *testing.T) {
	pool := requireDatabase(t)
	env := newTestEnv(t, pool, nil)

	for _, mode := range []string{"open", "invite", "closed"} {
		useRegistrationMode(t, pool, mode)
		res := env.do(t, http.MethodGet, "/api/auth/registration-policy", "", nil)
		if res.status != http.StatusOK {
			t.Fatalf("policy mode %s status = %d, body %s", mode, res.status, res.body)
		}
		body := decode(t, res.body)
		if body["mode"] != mode {
			t.Errorf("mode = %v, want %s", body["mode"], mode)
		}
		if body["usernamePattern"] != "^[a-z0-9]{3,30}$" {
			t.Errorf("usernamePattern = %v, want ^[a-z0-9]{3,30}$", body["usernamePattern"])
		}
		if body["usernameMinLength"] != float64(auth.UsernameMinLength) {
			t.Errorf("usernameMinLength = %v, want %d", body["usernameMinLength"], auth.UsernameMinLength)
		}
		if body["usernameMaxLength"] != float64(auth.UsernameMaxLength) {
			t.Errorf("usernameMaxLength = %v, want %d", body["usernameMaxLength"], auth.UsernameMaxLength)
		}
	}
}

// ---------------------------------------------------------------------------
// GET /api/auth/username-available
// ---------------------------------------------------------------------------

func TestAuthFlowsUsernameAvailable(t *testing.T) {
	pool := requireDatabase(t)
	env := newTestEnv(t, pool, nil)
	suffix := randomSuffix(t)
	takenName := "a" + suffix
	seedAccount(t, pool, accountSeed{Username: takenName, Password: "availability password 123"})

	cases := []struct {
		name          string
		query         string
		wantUsername  string
		wantAvailable bool
		wantReason    *string
	}{
		{"empty", "", "", false, strPtr("format")},
		{"too short", "ab", "ab", false, strPtr("format")},
		{"symbols", "bad-name", "bad-name", false, strPtr("format")},
		{"reserved mixed case", "AdMiN", "admin", false, strPtr("reserved")},
		{"taken case-insensitive", strings.ToUpper(takenName), takenName, false, strPtr("taken")},
		{"available", "free" + suffix, "free" + suffix, true, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := env.do(t, http.MethodGet,
				"/api/auth/username-available?username="+url.QueryEscape(tc.query), "", nil)
			if res.status != http.StatusOK {
				t.Fatalf("status = %d, body %s", res.status, res.body)
			}
			body := decode(t, res.body)
			if body["username"] != tc.wantUsername {
				t.Errorf("username = %v, want %s", body["username"], tc.wantUsername)
			}
			if body["available"] != tc.wantAvailable {
				t.Errorf("available = %v, want %v", body["available"], tc.wantAvailable)
			}
			reason, present := body["reason"]
			if !present {
				t.Fatalf("reason field missing: %s", res.body)
			}
			if tc.wantReason == nil {
				if reason != nil {
					t.Errorf("reason = %v, want null", reason)
				}
				return
			}
			if reason != *tc.wantReason {
				t.Errorf("reason = %v, want %s", reason, *tc.wantReason)
			}
		})
	}
}

func strPtr(s string) *string { return &s }

// TestAuthFlowsRegistrationValidation pins the 400 E_VALIDATION path for the
// input rules that do not need a database write.
func TestAuthFlowsRegistrationValidation(t *testing.T) {
	pool := requireDatabase(t)
	env := newTestEnv(t, pool, nil)
	useRegistrationMode(t, pool, "open")
	suffix := randomSuffix(t)

	cases := []struct {
		name string
		body string
	}{
		{"reserved username", `{"username":"admin","password":"valid password 123"}`},
		{"invalid username", fmt.Sprintf(`{"username":"bad-name-%s","password":"valid password 123"}`, suffix)},
		{"short password", fmt.Sprintf(`{"username":"v%s","password":"short"}`, suffix)},
		{"display name too long", fmt.Sprintf(`{"username":"d%s","password":"valid password 123","displayName":%q}`,
			suffix, strings.Repeat("长", 65))},
		{"empty body", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := env.do(t, http.MethodPost, "/api/auth/register/open", tc.body, nil)
			if res.status != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400 (body %s)", res.status, res.body)
			}
			if code := decode(t, res.body)["code"]; code != "E_VALIDATION" {
				t.Errorf("code = %v, want E_VALIDATION", code)
			}
		})
	}
	if n := countRows(t, pool, `SELECT count(*) FROM accounts WHERE username LIKE $1`, "v"+suffix); n != 0 {
		t.Errorf("accounts created by invalid registrations = %d, want 0", n)
	}
}

// ---------------------------------------------------------------------------
// POST /api/auth/register/open
// ---------------------------------------------------------------------------

func TestAuthFlowsRegisterOpen(t *testing.T) {
	pool := requireDatabase(t)
	env := newTestEnv(t, pool, nil)
	useRegistrationMode(t, pool, "open")
	suffix := randomSuffix(t)
	username := "o" + suffix
	password := "open registration 123"

	res := registerOpenRequest(t, env, username, password)
	if res.status != http.StatusOK {
		t.Fatalf("register status = %d, body %s", res.status, res.body)
	}
	account := bodyAccount(t, res.body)
	accountID, _ := account["id"].(string)
	if accountID == "" {
		t.Fatalf("account.id missing: %s", res.body)
	}
	cleanupAccount(t, pool, accountID)

	if account["username"] != username {
		t.Errorf("username = %v, want %s", account["username"], username)
	}
	if account["displayName"] != username {
		t.Errorf("displayName = %v, want the username default %s", account["displayName"], username)
	}
	if account["createdVia"] != "open" {
		t.Errorf("createdVia = %v, want open", account["createdVia"])
	}
	if account["role"] != "user" || account["realm"] != "external" || account["actorKind"] != "human" {
		t.Errorf("role/realm/actorKind = %v/%v/%v, want user/external/human", account["role"], account["realm"], account["actorKind"])
	}
	if account["mustChangePassword"] != false {
		t.Errorf("mustChangePassword = %v, want false", account["mustChangePassword"])
	}
	if _, ok := account["technical"].(map[string]any); !ok {
		t.Errorf("account.technical missing: %s", res.body)
	}
	if decode(t, res.body)["mustChangePassword"] != false {
		t.Errorf("response mustChangePassword = %v, want false", decode(t, res.body)["mustChangePassword"])
	}

	setCookie := res.header.Get("Set-Cookie")
	for _, want := range []string{"hive_session=", "HttpOnly", "SameSite=Lax", "Path=/", "Max-Age="} {
		if !strings.Contains(setCookie, want) {
			t.Errorf("Set-Cookie %q missing %q", setCookie, want)
		}
	}

	// The new session must be immediately usable.
	me := env.do(t, http.MethodGet, "/api/auth/me", "", nil)
	if me.status != http.StatusOK {
		t.Fatalf("me after registration status = %d, body %s", me.status, me.body)
	}
	if got := bodyAccount(t, me.body)["id"]; got != accountID {
		t.Errorf("me account id = %v, want %s", got, accountID)
	}

	// Database facts: created_via=open, credential, exactly one session,
	// register.open audit with the actor snapshot.
	var createdVia, role, status string
	var mustChange bool
	if err := pool.QueryRow(context.Background(), `
		SELECT created_via, role, status, must_change_password
		  FROM accounts WHERE id = $1::uuid`, accountID,
	).Scan(&createdVia, &role, &status, &mustChange); err != nil {
		t.Fatalf("load account: %v", err)
	}
	if createdVia != "open" || role != "user" || status != "active" || mustChange {
		t.Errorf("account row = (%s,%s,%s,%v), want (open,user,active,false)", createdVia, role, status, mustChange)
	}
	var hash string
	if err := pool.QueryRow(context.Background(),
		`SELECT password_hash FROM credentials WHERE account_id = $1::uuid AND provider = 'password'`,
		accountID).Scan(&hash); err != nil {
		t.Fatalf("load credential: %v", err)
	}
	if ok, err := auth.VerifyPassword(hash, password); err != nil || !ok {
		t.Errorf("stored credential does not verify the registration password (%v)", err)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM sessions WHERE account_id = $1::uuid`, accountID); n != 1 {
		t.Errorf("sessions = %d, want 1", n)
	}
	if n := countRows(t, pool,
		`SELECT count(*) FROM audit_events WHERE account_id = $1::uuid AND event_type = 'register.open'`,
		accountID); n != 1 {
		t.Errorf("register.open audits = %d, want 1", n)
	}
	var actor, summary string
	if err := pool.QueryRow(context.Background(), `
		SELECT actor_name, summary FROM audit_events
		 WHERE account_id = $1::uuid AND event_type = 'register.open'`, accountID,
	).Scan(&actor, &summary); err != nil {
		t.Fatalf("load register.open audit: %v", err)
	}
	if actor != username || summary != "开放注册" {
		t.Errorf("register.open audit = (%s,%s), want (%s,开放注册)", actor, summary, username)
	}

	// Duplicate username (case-insensitive normalization) is a conflict and
	// must not create a second row.
	dup := registerOpenRequest(t, env, strings.ToUpper(username), "another password 123")
	if dup.status != http.StatusConflict {
		t.Fatalf("duplicate status = %d, want 409 (body %s)", dup.status, dup.body)
	}
	if code := decode(t, dup.body)["code"]; code != "E_CONFLICT" {
		t.Errorf("duplicate code = %v, want E_CONFLICT", code)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM accounts WHERE username = $1`, username); n != 1 {
		t.Errorf("accounts with username %s = %d, want 1", username, n)
	}

	// Policy gate: closed rejects any open registration.
	useRegistrationMode(t, pool, "closed")
	blockedName := "z" + suffix
	blocked := registerOpenRequest(t, env, blockedName, "blocked registration 123")
	if blocked.status != http.StatusForbidden {
		t.Fatalf("closed status = %d, want 403 (body %s)", blocked.status, blocked.body)
	}
	if code := decode(t, blocked.body)["code"]; code != "E_FORBIDDEN" {
		t.Errorf("closed code = %v, want E_FORBIDDEN", code)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM accounts WHERE username = $1`, blockedName); n != 0 {
		t.Errorf("accounts for closed registration = %d, want 0", n)
	}
}

// ---------------------------------------------------------------------------
// POST /api/auth/register/invite
// ---------------------------------------------------------------------------

func TestAuthFlowsRegisterInvite(t *testing.T) {
	pool := requireDatabase(t)
	env := newTestEnv(t, pool, nil)
	useRegistrationMode(t, pool, "invite")
	suffix := randomSuffix(t)

	slug := "hive.test.cap" + suffix
	seedCapabilityDefinition(t, pool, slug, "测试能力", "grp"+suffix)
	code := inviteCode(suffix)
	inviteID := seedInvite(t, pool, inviteSeed{
		Code:       code,
		MaxUses:    2,
		GrantSlugs: []string{slug},
	})

	username := "i" + suffix
	password := "invite registration 123"
	res := registerInviteRequest(t, env, username, password, code)
	if res.status != http.StatusOK {
		t.Fatalf("invite register status = %d, body %s", res.status, res.body)
	}
	account := bodyAccount(t, res.body)
	accountID, _ := account["id"].(string)
	cleanupAccount(t, pool, accountID)
	if account["createdVia"] != "invite" {
		t.Errorf("createdVia = %v, want invite", account["createdVia"])
	}
	if account["realm"] != "external" || account["actorKind"] != "human" {
		t.Errorf("invite registration realm/actorKind = %v/%v, want external/human", account["realm"], account["actorKind"])
	}
	if n := countRows(t, pool, `SELECT count(*) FROM account_emails WHERE account_id = $1::uuid`, accountID); n != 0 {
		t.Errorf("invite registration created %d account_emails rows, want 0", n)
	}
	if account["mustChangePassword"] != false {
		t.Errorf("mustChangePassword = %v, want false", account["mustChangePassword"])
	}
	if !strings.Contains(res.header.Get("Set-Cookie"), "hive_session=") {
		t.Errorf("Set-Cookie missing session: %q", res.header.Get("Set-Cookie"))
	}

	// Invite bookkeeping and grants land in the same transaction.
	var usedCount, maxUses int
	if err := pool.QueryRow(context.Background(),
		`SELECT used_count, max_uses FROM invite_registrations WHERE id = $1::uuid`, inviteID,
	).Scan(&usedCount, &maxUses); err != nil {
		t.Fatalf("load invite: %v", err)
	}
	if usedCount != 1 || maxUses != 2 {
		t.Errorf("invite used/max = %d/%d, want 1/2", usedCount, maxUses)
	}
	if n := countRows(t, pool,
		`SELECT count(*) FROM invite_registration_redemptions WHERE invite_registration_id = $1::uuid AND account_id = $2::uuid`,
		inviteID, accountID); n != 1 {
		t.Errorf("redemptions = %d, want 1", n)
	}
	var grantSource string
	if err := pool.QueryRow(context.Background(), `
		SELECT source FROM capability_grants
		 WHERE account_id = $1::uuid AND capability_slug = $2`, accountID, slug,
	).Scan(&grantSource); err != nil {
		t.Fatalf("load invite grant: %v", err)
	}
	if grantSource != "invite" {
		t.Errorf("grant source = %s, want invite", grantSource)
	}
	for _, eventType := range []string{"register.invite", "invite.redeem"} {
		if n := countRows(t, pool,
			`SELECT count(*) FROM audit_events WHERE account_id = $1::uuid AND event_type = $2`,
			accountID, eventType); n != 1 {
			t.Errorf("%s audits = %d, want 1", eventType, n)
		}
	}

	// /me echoes the invite-granted capability.
	me := env.do(t, http.MethodGet, "/api/auth/me", "", nil)
	if me.status != http.StatusOK {
		t.Fatalf("me after invite registration status = %d, body %s", me.status, me.body)
	}
	capabilities, _ := decode(t, me.body)["capabilities"].([]any)
	found := false
	for _, item := range capabilities {
		if capability, ok := item.(map[string]any); ok && capability["slug"] == slug {
			found = true
			if capability["source"] != "invite" {
				t.Errorf("capability source = %v, want invite", capability["source"])
			}
		}
	}
	if !found {
		t.Errorf("me capabilities do not include %s: %s", slug, me.body)
	}

	// --- expired invite ---------------------------------------------------
	past := time.Now().Add(-2 * time.Hour)
	expiredCode := "HIVE-EXPIRED-" + strings.ToUpper(suffix)
	expiredID := seedInvite(t, pool, inviteSeed{Code: expiredCode, ExpiresAt: &past})
	expiredUser := "e" + suffix
	before := time.Now().Add(-time.Second)
	expired := registerInviteRequest(t, env, expiredUser, "expired invite 123", expiredCode)
	if expired.status != http.StatusBadRequest {
		t.Fatalf("expired invite status = %d, want 400 (body %s)", expired.status, expired.body)
	}
	if code := decode(t, expired.body)["code"]; code != "E_VALIDATION" {
		t.Errorf("expired invite code = %v, want E_VALIDATION", code)
	}
	if message := decode(t, expired.body)["message"]; message != "邀请码无效或不可用" {
		t.Errorf("expired invite message = %v", message)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM accounts WHERE username = $1`, expiredUser); n != 0 {
		t.Errorf("accounts for expired invite = %d, want 0", n)
	}
	if n := countRows(t, pool, `SELECT used_count FROM invite_registrations WHERE id = $1::uuid`, expiredID); n != 0 {
		t.Errorf("expired invite used_count = %d, want 0", n)
	}
	if reason := lastAuditReason(t, pool, "invite.reject", before); reason != "expired" {
		t.Errorf("invite.reject reason = %q, want expired", reason)
	}

	// --- exhausted invite -------------------------------------------------
	exhaustedCode := "HIVE-USED-" + strings.ToUpper(suffix)
	seedInvite(t, pool, inviteSeed{Code: exhaustedCode, MaxUses: 1, UsedCount: 1})
	exhaustedUser := "u" + suffix
	before = time.Now().Add(-time.Second)
	exhausted := registerInviteRequest(t, env, exhaustedUser, "exhausted invite 123", exhaustedCode)
	if exhausted.status != http.StatusBadRequest {
		t.Fatalf("exhausted invite status = %d, want 400 (body %s)", exhausted.status, exhausted.body)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM accounts WHERE username = $1`, exhaustedUser); n != 0 {
		t.Errorf("accounts for exhausted invite = %d, want 0", n)
	}
	if reason := lastAuditReason(t, pool, "invite.reject", before); reason != "exhausted" {
		t.Errorf("invite.reject reason = %q, want exhausted", reason)
	}

	// --- unknown code -----------------------------------------------------
	unknownUser := "n" + suffix
	before = time.Now().Add(-time.Second)
	unknown := registerInviteRequest(t, env, unknownUser, "unknown invite 123", "HIVE-NOT-FOUND-"+strings.ToUpper(suffix))
	if unknown.status != http.StatusBadRequest {
		t.Fatalf("unknown invite status = %d, want 400 (body %s)", unknown.status, unknown.body)
	}
	if reason := lastAuditReason(t, pool, "invite.reject", before); reason != "not_found" {
		t.Errorf("invite.reject reason = %q, want not_found", reason)
	}

	// --- policy gate: invite leg closed under open mode --------------------
	useRegistrationMode(t, pool, "open")
	gateUser := "g" + suffix
	gate := registerInviteRequest(t, env, gateUser, "policy gate password 123", code)
	if gate.status != http.StatusForbidden {
		t.Fatalf("invite under open mode status = %d, want 403 (body %s)", gate.status, gate.body)
	}
	if code := decode(t, gate.body)["code"]; code != "E_FORBIDDEN" {
		t.Errorf("invite under open mode code = %v, want E_FORBIDDEN", code)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM accounts WHERE username = $1`, gateUser); n != 0 {
		t.Errorf("accounts for policy-gated invite = %d, want 0", n)
	}
}

// ---------------------------------------------------------------------------
// POST /api/auth/password
// ---------------------------------------------------------------------------

func TestAuthFlowsChangePassword(t *testing.T) {
	pool := requireDatabase(t)
	primary := newTestEnv(t, pool, nil)
	otherEnv := newTestEnv(t, pool, nil)
	suffix := randomSuffix(t)
	username := "p" + suffix
	oldPassword := "initial password 123"
	newPassword := "rotated password 456"
	accountID := seedAccount(t, pool, accountSeed{
		Username:           username,
		Password:           oldPassword,
		MustChangePassword: true,
		CredentialExpiresAt: func() *time.Time {
			v := time.Now().Add(time.Hour)
			return &v
		}(),
	})
	if _, err := pool.Exec(context.Background(),
		`UPDATE accounts SET initial_password_expires_at = now() + interval '1 hour' WHERE id = $1::uuid`,
		accountID); err != nil {
		t.Fatalf("set initial password expiry: %v", err)
	}
	// A live PAT must be revoked together with the credential rotation.
	patToken := "hvt_pat_" + suffix
	if _, err := pool.Exec(context.Background(), `
		INSERT INTO api_tokens (account_id, name, prefix, token_hash, scopes)
		VALUES ($1::uuid, 'password rotation', $2, $3, ARRAY['tokens:read'])`,
		accountID, "hvt_pat_"+suffix[:4], session.HashToken(patToken)); err != nil {
		t.Fatalf("insert api token: %v", err)
	}

	loginOK(t, primary, username, oldPassword)
	loginOK(t, otherEnv, username, oldPassword)

	// A live chat site Bearer session must die with the password rotation.
	chatHash := sha256HexOf("chat-pwchange-" + suffix)
	if _, err := pool.Exec(context.Background(), `
		INSERT INTO chat_sessions (token_hash, account_id, expires_at)
		VALUES ($1, $2::uuid, now() + interval '1 hour')`, chatHash, accountID); err != nil {
		t.Fatalf("seed chat session: %v", err)
	}

	// Forced-change accounts reach this endpoint through the gate, but only
	// with the correct current password.
	wrong := primary.do(t, http.MethodPost, "/api/auth/password",
		fmt.Sprintf(`{"oldPassword":%q,"newPassword":%q}`, "definitely wrong 999", newPassword), nil)
	if wrong.status != http.StatusUnauthorized {
		t.Fatalf("wrong old password status = %d, want 401 (body %s)", wrong.status, wrong.body)
	}
	if code := decode(t, wrong.body)["code"]; code != "E_INVALID_CREDENTIALS" {
		t.Errorf("wrong old password code = %v, want E_INVALID_CREDENTIALS", code)
	}

	same := primary.do(t, http.MethodPost, "/api/auth/password",
		fmt.Sprintf(`{"oldPassword":%q,"newPassword":%q}`, oldPassword, oldPassword), nil)
	if same.status != http.StatusBadRequest {
		t.Fatalf("same password status = %d, want 400 (body %s)", same.status, same.body)
	}

	res := primary.do(t, http.MethodPost, "/api/auth/password",
		fmt.Sprintf(`{"oldPassword":%q,"newPassword":%q}`, oldPassword, newPassword), nil)
	if res.status != http.StatusOK {
		t.Fatalf("change password status = %d, body %s", res.status, res.body)
	}
	body := decode(t, res.body)
	if body["ok"] != true || body["mustChangePassword"] != false {
		t.Errorf("change password body = %s, want {ok:true,mustChangePassword:false}", res.body)
	}

	// The current session survives; every other session is revoked.
	if me := primary.do(t, http.MethodGet, "/api/auth/me", "", nil); me.status != http.StatusOK {
		t.Fatalf("current session after change status = %d, want 200 (body %s)", me.status, me.body)
	}
	if me := otherEnv.do(t, http.MethodGet, "/api/auth/me", "", nil); me.status != http.StatusUnauthorized {
		t.Errorf("other session after change status = %d, want 401 (body %s)", me.status, me.body)
	}
	if active := countRows(t, pool, `SELECT count(*) FROM chat_sessions WHERE account_id = $1::uuid AND revoked_at IS NULL`, accountID); active != 0 {
		t.Errorf("chat sessions after change = %d, want 0", active)
	}

	// Old password no longer works; the new one does.
	if old := primary.login(t, username, oldPassword); old.status != http.StatusUnauthorized {
		t.Errorf("login with old password status = %d, want 401 (body %s)", old.status, old.body)
	}
	loginOK(t, primary, username, newPassword)

	// Database facts: flags cleared, credential rotated, audit written.
	var mustChange bool
	var initialExpires, credentialExpires *time.Time
	if err := pool.QueryRow(context.Background(), `
		SELECT must_change_password, initial_password_expires_at
		  FROM accounts WHERE id = $1::uuid`, accountID,
	).Scan(&mustChange, &initialExpires); err != nil {
		t.Fatalf("load account flags: %v", err)
	}
	if mustChange || initialExpires != nil {
		t.Errorf("must_change_password=%v initial_password_expires_at=%v, want false/nil", mustChange, initialExpires)
	}
	var hash string
	if err := pool.QueryRow(context.Background(),
		`SELECT password_hash, expires_at FROM credentials WHERE account_id = $1::uuid AND provider = 'password'`,
		accountID).Scan(&hash, &credentialExpires); err != nil {
		t.Fatalf("load credential: %v", err)
	}
	if credentialExpires != nil {
		t.Errorf("credential expires_at = %v, want nil", credentialExpires)
	}
	if ok, err := auth.VerifyPassword(hash, newPassword); err != nil || !ok {
		t.Errorf("rotated credential does not verify the new password (%v)", err)
	}
	var revoked int
	if err := pool.QueryRow(context.Background(), `
		SELECT COALESCE((meta->>'revokedSessions')::int, -1) FROM audit_events
		 WHERE account_id = $1::uuid AND event_type = 'password.change'`, accountID,
	).Scan(&revoked); err != nil {
		t.Fatalf("load password.change audit: %v", err)
	}
	if revoked < 1 {
		t.Errorf("password.change meta.revokedSessions = %d, want >= 1", revoked)
	}
	if n := countRows(t, pool,
		`SELECT count(*) FROM api_tokens WHERE account_id = $1::uuid AND revoked_at IS NOT NULL`,
		accountID); n != 1 {
		t.Errorf("revoked API tokens after password change = %d, want 1", n)
	}
	if n := countRows(t, pool,
		`SELECT count(*) FROM audit_events WHERE account_id = $1::uuid AND event_type = 'token.revoke'`,
		accountID); n != 1 {
		t.Errorf("token.revoke audits after password change = %d, want 1", n)
	}
}

func TestAuthFlowsChangePasswordRejectsMissingAndMachineCredentials(t *testing.T) {
	pool := requireDatabase(t)
	env := newTestEnv(t, pool, nil)

	// Anonymous request: session middleware rejects before the handler.
	anonymous := env.do(t, http.MethodPost, "/api/auth/password",
		`{"oldPassword":"whatever 123","newPassword":"rotated password 456"}`, nil)
	if anonymous.status != http.StatusUnauthorized {
		t.Fatalf("anonymous change password status = %d, want 401 (body %s)", anonymous.status, anonymous.body)
	}

	// A PAT is a machine credential: it cannot rotate the password even when
	// the request is otherwise authorized.
	suffix := randomSuffix(t)
	username := "m" + suffix
	accountID := seedAccount(t, pool, accountSeed{Username: username, Password: "machine password 123"})
	rawToken := "hvt_" + suffix + "0123456789"
	if _, err := pool.Exec(context.Background(), `
		INSERT INTO api_tokens (account_id, name, prefix, token_hash, scopes)
		VALUES ($1::uuid, 'machine test', $2, $3, ARRAY['tokens:read'])`,
		accountID, "hvt_"+suffix, session.HashToken(rawToken)); err != nil {
		t.Fatalf("insert api token: %v", err)
	}
	machine := env.do(t, http.MethodPost, "/api/auth/password",
		`{"oldPassword":"machine password 123","newPassword":"rotated password 456"}`,
		map[string]string{"Authorization": "Bearer " + rawToken})
	if machine.status != http.StatusForbidden {
		t.Fatalf("machine change password status = %d, want 403 (body %s)", machine.status, machine.body)
	}
	if code := decode(t, machine.body)["code"]; code != "E_FORBIDDEN" {
		t.Errorf("machine change password code = %v, want E_FORBIDDEN", code)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM sessions WHERE account_id = $1::uuid`, accountID); n != 0 {
		t.Errorf("sessions created for machine change = %d, want 0", n)
	}
}

// TestAuthFlowsRegistrationAuditFailClosed proves the account insert rolls
// back when the registration audit cannot be written.
func TestAuthFlowsRegistrationAuditFailClosed(t *testing.T) {
	pool := requireDatabase(t)
	env := newTestEnv(t, pool, nil)
	useRegistrationMode(t, pool, "open")
	suffix := randomSuffix(t)

	fn := "test_fail_register_audit_" + suffix
	trigger := "test_fail_register_audit_" + suffix
	if _, err := pool.Exec(context.Background(), fmt.Sprintf(`
		CREATE OR REPLACE FUNCTION %s() RETURNS trigger LANGUAGE plpgsql AS $fn$
		BEGIN
		  IF NEW.event_type = 'register.open' THEN RAISE EXCEPTION 'injected registration audit failure'; END IF;
		  RETURN NEW;
		END $fn$;
		CREATE TRIGGER %s BEFORE INSERT ON audit_events
		FOR EACH ROW EXECUTE FUNCTION %s();`, fn, trigger, fn)); err != nil {
		t.Fatalf("create audit failure trigger: %v", err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(),
			fmt.Sprintf(`DROP TRIGGER IF EXISTS %s ON audit_events; DROP FUNCTION IF EXISTS %s();`, trigger, fn))
	})

	username := "f" + suffix
	res := registerOpenRequest(t, env, username, "audit fail closed 123")
	if res.status != http.StatusInternalServerError {
		t.Fatalf("register with failing audit status = %d, want 500 (body %s)", res.status, res.body)
	}
	if code := decode(t, res.body)["code"]; code != "E_INTERNAL" {
		t.Errorf("register fail-closed code = %v, want E_INTERNAL", code)
	}
	if res.header.Get("Set-Cookie") != "" {
		t.Errorf("fail-closed registration must not set a cookie: %q", res.header.Get("Set-Cookie"))
	}
	if n := countRows(t, pool, `SELECT count(*) FROM accounts WHERE username = $1`, username); n != 0 {
		t.Errorf("accounts after audit failure = %d, want 0", n)
	}
}

// TestAuthFlowsChangePasswordAuditFailClosed proves the credential rotation
// and the session revocation roll back when the password.change audit cannot
// be written.
func TestAuthFlowsChangePasswordAuditFailClosed(t *testing.T) {
	pool := requireDatabase(t)
	primary := newTestEnv(t, pool, nil)
	otherEnv := newTestEnv(t, pool, nil)
	suffix := randomSuffix(t)
	username := "q" + suffix
	oldPassword := "audit fail old 123"
	newPassword := "audit fail new 456"
	accountID := seedAccount(t, pool, accountSeed{
		Username:           username,
		Password:           oldPassword,
		MustChangePassword: true,
	})
	loginOK(t, primary, username, oldPassword)
	loginOK(t, otherEnv, username, oldPassword)

	fn := "test_fail_password_audit_" + suffix
	trigger := "test_fail_password_audit_" + suffix
	if _, err := pool.Exec(context.Background(), fmt.Sprintf(`
		CREATE OR REPLACE FUNCTION %s() RETURNS trigger LANGUAGE plpgsql AS $fn$
		BEGIN
		  IF NEW.event_type = 'password.change' THEN RAISE EXCEPTION 'injected password audit failure'; END IF;
		  RETURN NEW;
		END $fn$;
		CREATE TRIGGER %s BEFORE INSERT ON audit_events
		FOR EACH ROW EXECUTE FUNCTION %s();`, fn, trigger, fn)); err != nil {
		t.Fatalf("create audit failure trigger: %v", err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(),
			fmt.Sprintf(`DROP TRIGGER IF EXISTS %s ON audit_events; DROP FUNCTION IF EXISTS %s();`, trigger, fn))
	})

	res := primary.do(t, http.MethodPost, "/api/auth/password",
		fmt.Sprintf(`{"oldPassword":%q,"newPassword":%q}`, oldPassword, newPassword), nil)
	if res.status != http.StatusInternalServerError {
		t.Fatalf("change password with failing audit status = %d, want 500 (body %s)", res.status, res.body)
	}
	if code := decode(t, res.body)["code"]; code != "E_INTERNAL" {
		t.Errorf("change password fail-closed code = %v, want E_INTERNAL", code)
	}

	// Nothing changed: old password still verifies, forced-change flag stays,
	// and both sessions remain live.
	var hash string
	if err := pool.QueryRow(context.Background(),
		`SELECT password_hash FROM credentials WHERE account_id = $1::uuid AND provider = 'password'`,
		accountID).Scan(&hash); err != nil {
		t.Fatalf("load credential: %v", err)
	}
	if ok, err := auth.VerifyPassword(hash, oldPassword); err != nil || !ok {
		t.Errorf("credential changed despite audit failure (%v)", err)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM sessions WHERE account_id = $1::uuid`, accountID); n != 2 {
		t.Errorf("sessions after audit failure = %d, want 2", n)
	}
	var mustChange bool
	if err := pool.QueryRow(context.Background(),
		`SELECT must_change_password FROM accounts WHERE id = $1::uuid`, accountID).Scan(&mustChange); err != nil {
		t.Fatalf("load must_change_password: %v", err)
	}
	if !mustChange {
		t.Error("must_change_password cleared despite audit failure")
	}
	if me := otherEnv.do(t, http.MethodGet, "/api/auth/me", "", nil); me.status != http.StatusOK {
		t.Errorf("other session after failed change status = %d, want 200 (body %s)", me.status, me.body)
	}
}
