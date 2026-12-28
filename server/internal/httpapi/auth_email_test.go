package httpapi_test

import (
	"context"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jixoai/fde2e-hive/server/internal/httpapi"
	"github.com/jixoai/fde2e-hive/server/internal/systemmail"
)

// fakeSystemMailer captures delivered messages; tests extract the code from
// the plain-text body. Codes must never reach logs, audit rows or responses.
type fakeSystemMailer struct {
	mu       sync.Mutex
	messages []systemmail.Message
	fail     bool
}

func (f *fakeSystemMailer) Send(_ context.Context, msg systemmail.Message) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail {
		return "<fake-failed@test>", fmt.Errorf("fake delivery failure")
	}
	f.messages = append(f.messages, msg)
	return fmt.Sprintf("<fake-%d@test>", len(f.messages)), nil
}

func (f *fakeSystemMailer) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.messages)
}

var sixDigitCode = regexp.MustCompile(`\b\d{6}\b`)

func (f *fakeSystemMailer) lastCode(t *testing.T) string {
	t.Helper()
	return f.codeAt(t, f.count()-1)
}

func (f *fakeSystemMailer) codeAt(t *testing.T, index int) string {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if index < 0 || index >= len(f.messages) {
		t.Fatalf("system mail index %d out of range (%d messages)", index, len(f.messages))
	}
	msg := f.messages[index]
	matches := sixDigitCode.FindAllString(msg.Text, -1)
	if len(matches) == 0 {
		t.Fatalf("delivered message has no 6-digit code: %q", msg.Text)
	}
	return matches[0]
}

func newMailerEnv(t *testing.T, pool *pgxpool.Pool, mailer *fakeSystemMailer) *testEnv {
	t.Helper()
	return newTestEnv(t, pool, func(cfg *httpapi.Config) {
		cfg.SystemMailer = mailer
	})
}

// seedAccountEmail inserts one active email identity for the account.
func seedAccountEmail(t *testing.T, pool *pgxpool.Pool, accountID, address, source string, primary bool) string {
	t.Helper()
	var id string
	err := pool.QueryRow(context.Background(), `
		INSERT INTO account_emails (account_id, address, source, is_primary, verified_at)
		VALUES ($1::uuid, $2, $3, $4, now())
		RETURNING id::text`, accountID, strings.ToLower(address), source, primary).Scan(&id)
	if err != nil {
		t.Fatalf("seed account email %s: %v", address, err)
	}
	return id
}

func TestEmailCodeLogin(t *testing.T) {
	pool := requireDatabase(t)
	mailer := &fakeSystemMailer{}
	env := newMailerEnv(t, pool, mailer)
	suffix := randomSuffix(t)
	username := "eml" + suffix
	password := "email login password 123"
	accountID := seedAccount(t, pool, accountSeed{Username: username, Password: password})
	email := username + "@fde2e.com"
	seedAccountEmail(t, pool, accountID, email, "mailbox", true)

	// Start is case-insensitive and always 202.
	start := env.do(t, http.MethodPost, "/api/auth/email/start",
		fmt.Sprintf(`{"email":%q}`, strings.ToUpper(email)), nil)
	if start.status != http.StatusAccepted {
		t.Fatalf("email start status = %d, want 202 (body %s)", start.status, start.body)
	}
	if got := decode(t, start.body)["expiresInSeconds"]; got != float64(600) {
		t.Errorf("expiresInSeconds = %v, want 600", got)
	}
	if mailer.count() != 1 {
		t.Fatalf("delivered messages = %d, want 1", mailer.count())
	}
	code := mailer.lastCode(t)

	var storedHash string
	if err := pool.QueryRow(context.Background(), `
		SELECT code_hash FROM email_login_codes
		WHERE address = $1 AND purpose = 'login'
		ORDER BY created_at DESC LIMIT 1`, email).Scan(&storedHash); err != nil {
		t.Fatalf("load stored code hash: %v", err)
	}
	if len(storedHash) != 64 || strings.Contains(storedHash, code) {
		t.Fatalf("stored code hash looks wrong: %q", storedHash)
	}
	if strings.Contains(string(start.body), code) {
		t.Fatal("start response leaked the verification code")
	}
	var auditMeta string
	if err := pool.QueryRow(context.Background(), `
		SELECT meta::text FROM audit_events
		WHERE event_type = 'email.code.send' AND actor_name = $1
		ORDER BY created_at DESC LIMIT 1`, email).Scan(&auditMeta); err != nil {
		t.Fatalf("load send audit: %v", err)
	}
	if strings.Contains(auditMeta, code) {
		t.Fatal("audit meta leaked the verification code")
	}

	// Wrong code is a uniform 401 and increments attempts.
	wrongCode := "000000"
	if wrongCode == code {
		wrongCode = "000001"
	}
	wrong := env.do(t, http.MethodPost, "/api/auth/email/verify",
		fmt.Sprintf(`{"email":%q,"code":%q}`, email, wrongCode), nil)
	if wrong.status != http.StatusUnauthorized {
		t.Fatalf("wrong code status = %d, want 401 (body %s)", wrong.status, wrong.body)
	}
	if got := decode(t, wrong.body)["code"]; got != "E_INVALID_CREDENTIALS" {
		t.Errorf("wrong code error = %v", got)
	}
	var attempts int
	if err := pool.QueryRow(context.Background(), `
		SELECT attempts FROM email_login_codes
		WHERE address = $1 AND purpose = 'login'
		ORDER BY created_at DESC LIMIT 1`, email).Scan(&attempts); err != nil {
		t.Fatalf("load attempts: %v", err)
	}
	if attempts != 1 {
		t.Errorf("attempts = %d, want 1", attempts)
	}

	// Correct code creates a session and consumes the code.
	ok := env.do(t, http.MethodPost, "/api/auth/email/verify",
		fmt.Sprintf(`{"email":%q,"code":%q}`, email, code), nil)
	if ok.status != http.StatusOK {
		t.Fatalf("email verify status = %d, want 200 (body %s)", ok.status, ok.body)
	}
	cookies := env.client.Jar.Cookies(serverURL(t, env))
	foundCookie := false
	for _, c := range cookies {
		if c.Name == "hive_session" && c.Value != "" {
			foundCookie = true
		}
	}
	if !foundCookie {
		t.Error("email login did not set a session cookie")
	}
	if got := bodyAccount(t, ok.body)["username"]; got != username {
		t.Errorf("login account = %v, want %s", got, username)
	}
	var consumed bool
	var consumedAttempts int
	if err := pool.QueryRow(context.Background(), `
		SELECT consumed_at IS NOT NULL, attempts FROM email_login_codes
		WHERE address = $1 AND purpose = 'login'
		ORDER BY created_at DESC LIMIT 1`, email).Scan(&consumed, &consumedAttempts); err != nil {
		t.Fatalf("load consumed code: %v", err)
	}
	if !consumed {
		t.Error("successful verify did not consume the code")
	}
	if consumedAttempts != 2 {
		t.Errorf("consumed attempts = %d, want 2 (wrong + success)", consumedAttempts)
	}
	var actor string
	if err := pool.QueryRow(context.Background(), `
		SELECT actor_name FROM audit_events
		WHERE event_type = 'login.email.ok' AND account_id = $1::uuid
		ORDER BY created_at DESC LIMIT 1`, accountID).Scan(&actor); err != nil {
		t.Fatalf("load login.email.ok audit: %v", err)
	}
	if actor != email {
		t.Errorf("login.email.ok actor = %q, want normalized email %q", actor, email)
	}
	if sessions := countRows(t, pool, `SELECT count(*) FROM sessions WHERE account_id = $1::uuid`, accountID); sessions != 1 {
		t.Errorf("sessions = %d, want 1", sessions)
	}

	// Replay of a consumed code fails.
	replay := env.do(t, http.MethodPost, "/api/auth/email/verify",
		fmt.Sprintf(`{"email":%q,"code":%q}`, email, code), nil)
	if replay.status != http.StatusUnauthorized {
		t.Fatalf("replay status = %d, want 401 (body %s)", replay.status, replay.body)
	}

	// Hourly send limit: 4 more starts reach 5; the 6th is 429.
	for i := 0; i < 4; i++ {
		res := env.do(t, http.MethodPost, "/api/auth/email/start",
			fmt.Sprintf(`{"email":%q}`, email), nil)
		if res.status != http.StatusAccepted {
			t.Fatalf("start %d status = %d (body %s)", i+2, res.status, res.body)
		}
	}
	limited := env.do(t, http.MethodPost, "/api/auth/email/start",
		fmt.Sprintf(`{"email":%q}`, email), nil)
	if limited.status != http.StatusTooManyRequests {
		t.Fatalf("6th start status = %d, want 429 (body %s)", limited.status, limited.body)
	}
	if got := decode(t, limited.body)["code"]; got != "E_RATE_LIMITED" {
		t.Errorf("limited error = %v, want E_RATE_LIMITED", got)
	}
}

func TestEmailCodeStartConcurrentLimitIsAtomic(t *testing.T) {
	pool := requireDatabase(t)
	mailer := &fakeSystemMailer{}
	env := newMailerEnv(t, pool, mailer)
	suffix := randomSuffix(t)
	username := "cc" + suffix
	accountID := seedAccount(t, pool, accountSeed{Username: username, Password: "concurrent password 123"})
	email := username + "@fde2e.com"
	seedAccountEmail(t, pool, accountID, email, "mailbox", true)

	const requests = 25
	statuses := make(chan int, requests)
	var wg sync.WaitGroup
	for i := 0; i < requests; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			req, err := http.NewRequest(http.MethodPost, env.server.URL+"/api/auth/email/start",
				strings.NewReader(fmt.Sprintf(`{"email":%q}`, email)))
			if err != nil {
				statuses <- 0
				return
			}
			req.Header.Set("Content-Type", "application/json")
			resp, err := env.client.Do(req)
			if err != nil {
				statuses <- 0
				return
			}
			_ = resp.Body.Close()
			statuses <- resp.StatusCode
		}()
	}
	wg.Wait()
	close(statuses)

	accepted, limited := 0, 0
	for status := range statuses {
		switch status {
		case http.StatusAccepted:
			accepted++
		case http.StatusTooManyRequests:
			limited++
		}
	}
	if accepted != 5 || limited != requests-5 {
		t.Fatalf("concurrent starts accepted=%d limited=%d, want 5/%d", accepted, limited, requests-5)
	}
	if rows := countRows(t, pool, `SELECT count(*) FROM email_login_codes WHERE address = $1`, email); rows != 5 {
		t.Errorf("stored codes = %d, want 5", rows)
	}
	if live := countRows(t, pool, `SELECT count(*) FROM email_login_codes WHERE address = $1 AND consumed_at IS NULL`, email); live != 1 {
		t.Errorf("live codes = %d, want 1", live)
	}
}

func TestEmailCodeRotationInvalidatesOlderAndPasswordChangeClearsCodes(t *testing.T) {
	pool := requireDatabase(t)
	mailer := &fakeSystemMailer{}
	env := newMailerEnv(t, pool, mailer)
	suffix := randomSuffix(t)
	username := "rot" + suffix
	oldPassword := "rotation password 123"
	newPassword := "rotation password 456"
	accountID := seedAccount(t, pool, accountSeed{Username: username, Password: oldPassword})
	email := username + "@fde2e.com"
	seedAccountEmail(t, pool, accountID, email, "mailbox", true)

	start := env.do(t, http.MethodPost, "/api/auth/email/start", fmt.Sprintf(`{"email":%q}`, email), nil)
	if start.status != http.StatusAccepted {
		t.Fatalf("first start status = %d", start.status)
	}
	code1 := mailer.codeAt(t, 0)
	start = env.do(t, http.MethodPost, "/api/auth/email/start", fmt.Sprintf(`{"email":%q}`, email), nil)
	if start.status != http.StatusAccepted {
		t.Fatalf("second start status = %d", start.status)
	}
	code2 := mailer.codeAt(t, 1)

	// The second start invalidates the first code.
	replay := env.do(t, http.MethodPost, "/api/auth/email/verify",
		fmt.Sprintf(`{"email":%q,"code":%q}`, email, code1), nil)
	if replay.status != http.StatusUnauthorized {
		t.Fatalf("old code after second start = %d, want 401 (body %s)", replay.status, replay.body)
	}
	verify := env.do(t, http.MethodPost, "/api/auth/email/verify",
		fmt.Sprintf(`{"email":%q,"code":%q}`, email, code2), nil)
	if verify.status != http.StatusOK {
		t.Fatalf("latest code status = %d, want 200 (body %s)", verify.status, verify.body)
	}

	// A password change must burn any code issued before it.
	start = env.do(t, http.MethodPost, "/api/auth/email/start", fmt.Sprintf(`{"email":%q}`, email), nil)
	if start.status != http.StatusAccepted {
		t.Fatalf("post-login start status = %d", start.status)
	}
	code3 := mailer.lastCode(t)
	change := env.do(t, http.MethodPost, "/api/auth/password",
		fmt.Sprintf(`{"oldPassword":%q,"newPassword":%q}`, oldPassword, newPassword), nil)
	if change.status != http.StatusOK {
		t.Fatalf("password change status = %d, want 200 (body %s)", change.status, change.body)
	}
	after := env.do(t, http.MethodPost, "/api/auth/email/verify",
		fmt.Sprintf(`{"email":%q,"code":%q}`, email, code3), nil)
	if after.status != http.StatusUnauthorized {
		t.Fatalf("pre-change code after password change = %d, want 401 (body %s)", after.status, after.body)
	}
}

func TestAdminResetInitialPasswordClearsEmailCodes(t *testing.T) {
	pool := requireDatabase(t)
	mailer := &fakeSystemMailer{}
	env := newMailerEnv(t, pool, mailer)
	suffix := randomSuffix(t)
	adminUsername := "adm" + suffix
	seedAdminAccount(t, pool, adminUsername, "admin reset password 123")
	loginOK(t, env, adminUsername, "admin reset password 123")

	targetUsername := "trg" + suffix
	targetID := seedAccount(t, pool, accountSeed{Username: targetUsername, Password: "target reset password 123"})
	email := targetUsername + "@fde2e.com"
	seedAccountEmail(t, pool, targetID, email, "mailbox", true)
	chatHash := sha256HexOf("chat-admin-reset-" + suffix)
	if _, err := pool.Exec(context.Background(), `
		INSERT INTO chat_sessions (token_hash, account_id, expires_at)
		VALUES ($1, $2::uuid, now() + interval '1 hour')`, chatHash, targetID); err != nil {
		t.Fatalf("seed chat session: %v", err)
	}

	start := env.do(t, http.MethodPost, "/api/auth/email/start", fmt.Sprintf(`{"email":%q}`, email), nil)
	if start.status != http.StatusAccepted {
		t.Fatalf("start status = %d", start.status)
	}
	code := mailer.lastCode(t)
	reset := env.do(t, http.MethodPost, "/api/admin/accounts/"+targetID+"/reset-initial-password", "", nil)
	if reset.status != http.StatusOK {
		t.Fatalf("admin reset status = %d, want 200 (body %s)", reset.status, reset.body)
	}
	if active := countRows(t, pool, `SELECT count(*) FROM chat_sessions WHERE account_id = $1::uuid AND revoked_at IS NULL`, targetID); active != 0 {
		t.Errorf("chat sessions after admin reset = %d, want 0", active)
	}
	after := env.do(t, http.MethodPost, "/api/auth/email/verify",
		fmt.Sprintf(`{"email":%q,"code":%q}`, email, code), nil)
	if after.status != http.StatusUnauthorized {
		t.Fatalf("OTP after admin reset = %d, want 401 (body %s)", after.status, after.body)
	}
}

func TestLoginConcurrentFailureDoesNotLeakIdentifierExistence(t *testing.T) {
	pool := requireDatabase(t)
	env := newTestEnv(t, pool, nil)
	suffix := randomSuffix(t)
	username := "obf" + suffix
	seedAccount(t, pool, accountSeed{Username: username, Password: "real obfuscated password 123"})

	run := func(identifier string) []int {
		const requests = 6
		statuses := make(chan int, requests)
		var wg sync.WaitGroup
		for i := 0; i < requests; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				req, err := http.NewRequest(http.MethodPost, env.server.URL+"/api/auth/login",
					strings.NewReader(fmt.Sprintf(`{"identifier":%q,"password":"wrong password"}`, identifier)))
				if err != nil {
					statuses <- 0
					return
				}
				req.Header.Set("Content-Type", "application/json")
				resp, err := env.client.Do(req)
				if err != nil {
					statuses <- 0
					return
				}
				_ = resp.Body.Close()
				statuses <- resp.StatusCode
			}()
		}
		wg.Wait()
		close(statuses)
		out := make([]int, 0, requests)
		for status := range statuses {
			out = append(out, status)
		}
		return out
	}

	known := run(username)
	unknown := run("missing" + suffix)
	for _, status := range append(known, unknown...) {
		if status != http.StatusUnauthorized {
			t.Fatalf("concurrent wrong-password statuses known=%v unknown=%v, want all 401", known, unknown)
		}
	}
}

func TestEmailCodeStartUnknownAddressIsUniform(t *testing.T) {
	pool := requireDatabase(t)
	mailer := &fakeSystemMailer{}
	env := newMailerEnv(t, pool, mailer)
	suffix := randomSuffix(t)
	unknown := "nobody" + suffix + "@fde2e.com"

	res := env.do(t, http.MethodPost, "/api/auth/email/start",
		fmt.Sprintf(`{"email":%q}`, unknown), nil)
	if res.status != http.StatusAccepted {
		t.Fatalf("unknown email start status = %d, want 202 (body %s)", res.status, res.body)
	}
	if mailer.count() != 0 {
		t.Errorf("unknown address triggered %d deliveries, want 0", mailer.count())
	}
	if n := countRows(t, pool, `SELECT count(*) FROM email_login_codes WHERE address = $1`, unknown); n != 1 {
		t.Errorf("rate-limit row for unknown address = %d, want 1", n)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM account_emails WHERE address = $1`, unknown); n != 0 {
		t.Error("start must not create an email identity")
	}

	verify := env.do(t, http.MethodPost, "/api/auth/email/verify",
		fmt.Sprintf(`{"email":%q,"code":"123456"}`, unknown), nil)
	if verify.status != http.StatusUnauthorized {
		t.Errorf("unknown email verify status = %d, want 401 (body %s)", verify.status, verify.body)
	}
}

func TestEmailCodeLoginRejectsInactiveAccount(t *testing.T) {
	pool := requireDatabase(t)
	mailer := &fakeSystemMailer{}
	env := newMailerEnv(t, pool, mailer)
	suffix := randomSuffix(t)
	username := "emlban" + suffix
	password := "email ban password 123"
	accountID := seedAccount(t, pool, accountSeed{Username: username, Password: password})
	email := username + "@fde2e.com"
	seedAccountEmail(t, pool, accountID, email, "mailbox", true)

	start := env.do(t, http.MethodPost, "/api/auth/email/start",
		fmt.Sprintf(`{"email":%q}`, email), nil)
	if start.status != http.StatusAccepted {
		t.Fatalf("start status = %d (body %s)", start.status, start.body)
	}
	code := mailer.lastCode(t)

	if _, err := pool.Exec(context.Background(),
		`UPDATE accounts SET status = 'banned' WHERE id = $1::uuid`, accountID); err != nil {
		t.Fatalf("ban account: %v", err)
	}
	verify := env.do(t, http.MethodPost, "/api/auth/email/verify",
		fmt.Sprintf(`{"email":%q,"code":%q}`, email, code), nil)
	if verify.status != http.StatusUnauthorized {
		t.Fatalf("banned verify status = %d, want 401 (body %s)", verify.status, verify.body)
	}
	if sessions := countRows(t, pool, `SELECT count(*) FROM sessions WHERE account_id = $1::uuid`, accountID); sessions != 0 {
		t.Errorf("sessions for banned account = %d, want 0", sessions)
	}
	var reason string
	if err := pool.QueryRow(context.Background(), `
		SELECT meta->>'reason' FROM audit_events
		WHERE event_type = 'login.email.fail' AND actor_name = $1
		ORDER BY created_at DESC LIMIT 1`, email).Scan(&reason); err != nil {
		t.Fatalf("load failure audit: %v", err)
	}
	if reason != "identity_inactive" {
		t.Errorf("failure reason = %q, want identity_inactive", reason)
	}
}

func TestEmailPasswordLogin(t *testing.T) {
	pool := requireDatabase(t)
	env := newTestEnv(t, pool, nil)
	suffix := randomSuffix(t)
	username := "emlpw" + suffix
	password := "email password login 123"
	accountID := seedAccount(t, pool, accountSeed{Username: username, Password: password})
	email := username + "@fde2e.com"
	seedAccountEmail(t, pool, accountID, email, "mailbox", true)

	res := env.do(t, http.MethodPost, "/api/auth/login",
		fmt.Sprintf(`{"identifier":%q,"password":%q}`, strings.ToUpper(email), password), nil)
	if res.status != http.StatusOK {
		t.Fatalf("email password login status = %d, want 200 (body %s)", res.status, res.body)
	}
	if got := bodyAccount(t, res.body)["username"]; got != username {
		t.Errorf("login account = %v, want %s", got, username)
	}
	var actor string
	if err := pool.QueryRow(context.Background(), `
		SELECT actor_name FROM audit_events
		WHERE event_type = 'login.ok' AND account_id = $1::uuid
		ORDER BY created_at DESC LIMIT 1`, accountID).Scan(&actor); err != nil {
		t.Fatalf("load login audit: %v", err)
	}
	if actor != email {
		t.Errorf("login.ok actor = %q, want normalized email %q", actor, email)
	}
	var via string
	if err := pool.QueryRow(context.Background(), `
		SELECT meta->>'via' FROM audit_events
		WHERE event_type = 'login.ok' AND account_id = $1::uuid
		ORDER BY created_at DESC LIMIT 1`, accountID).Scan(&via); err != nil {
		t.Fatalf("load login via: %v", err)
	}
	if via != "email" {
		t.Errorf("login.ok via = %q, want email", via)
	}

	// A missing email identity keeps the uniform 401.
	unknown := env.do(t, http.MethodPost, "/api/auth/login",
		fmt.Sprintf(`{"identifier":%q,"password":%q}`, "missing"+suffix+"@fde2e.com", password), nil)
	if unknown.status != http.StatusUnauthorized {
		t.Fatalf("unknown email status = %d, want 401 (body %s)", unknown.status, unknown.body)
	}
	if decode(t, unknown.body)["message"] != decode(t, env.login(t, username, "wrong password 123").body)["message"] {
		t.Error("unknown email and wrong password responses differ")
	}
}

func TestPasswordEmailReset(t *testing.T) {
	pool := requireDatabase(t)
	mailer := &fakeSystemMailer{}
	env := newMailerEnv(t, pool, mailer)
	suffix := randomSuffix(t)
	username := "rst" + suffix
	oldPassword := "old reset password 123"
	newPassword := "new reset password 456"
	accountID := seedAccount(t, pool, accountSeed{Username: username, Password: oldPassword})
	email := username + "@fde2e.com"
	seedAccountEmail(t, pool, accountID, email, "mailbox", true)

	// A live session must be revoked by the reset.
	loginOK(t, env, username, oldPassword)
	if sessions := countRows(t, pool, `SELECT count(*) FROM sessions WHERE account_id = $1::uuid`, accountID); sessions != 1 {
		t.Fatalf("pre-reset sessions = %d, want 1", sessions)
	}
	chatHash := sha256HexOf("chat-reset-" + suffix)
	if _, err := pool.Exec(context.Background(), `
		INSERT INTO chat_sessions (token_hash, account_id, expires_at)
		VALUES ($1, $2::uuid, now() + interval '1 hour')`, chatHash, accountID); err != nil {
		t.Fatalf("seed chat session: %v", err)
	}

	start := env.do(t, http.MethodPost, "/api/auth/password/email/start",
		fmt.Sprintf(`{"email":%q}`, email), nil)
	if start.status != http.StatusAccepted {
		t.Fatalf("reset start status = %d, want 202 (body %s)", start.status, start.body)
	}
	code := mailer.lastCode(t)
	if !strings.Contains(mailer.messages[len(mailer.messages)-1].Subject, "密码重置") {
		t.Errorf("reset subject = %q", mailer.messages[len(mailer.messages)-1].Subject)
	}

	verify := env.do(t, http.MethodPost, "/api/auth/password/email/verify",
		fmt.Sprintf(`{"email":%q,"code":%q,"newPassword":%q}`, email, code, newPassword), nil)
	if verify.status != http.StatusOK {
		t.Fatalf("reset verify status = %d, want 200 (body %s)", verify.status, verify.body)
	}
	if ok, _ := decode(t, verify.body)["ok"].(bool); !ok {
		t.Errorf("reset response = %s", verify.body)
	}
	if sessions := countRows(t, pool, `SELECT count(*) FROM sessions WHERE account_id = $1::uuid`, accountID); sessions != 0 {
		t.Errorf("sessions after reset = %d, want 0", sessions)
	}
	if active := countRows(t, pool, `SELECT count(*) FROM chat_sessions WHERE account_id = $1::uuid AND revoked_at IS NULL`, accountID); active != 0 {
		t.Errorf("chat sessions after reset = %d, want 0", active)
	}
	if res := env.login(t, username, oldPassword); res.status != http.StatusUnauthorized {
		t.Errorf("old password login status = %d, want 401", res.status)
	}
	loginOK(t, env, username, newPassword)

	var count int
	if err := pool.QueryRow(context.Background(), `
		SELECT count(*) FROM audit_events
		WHERE event_type = 'password.reset.email' AND account_id = $1::uuid`, accountID).Scan(&count); err != nil {
		t.Fatalf("load reset audit: %v", err)
	}
	if count != 1 {
		t.Errorf("password.reset.email audits = %d, want 1", count)
	}
	if strings.Contains(string(verify.body), code) {
		t.Error("reset response leaked the verification code")
	}

	// The reset code is single-use.
	replay := env.do(t, http.MethodPost, "/api/auth/password/email/verify",
		fmt.Sprintf(`{"email":%q,"code":%q,"newPassword":%q}`, email, code, "another password 789"), nil)
	if replay.status != http.StatusUnauthorized {
		t.Errorf("reset replay status = %d, want 401 (body %s)", replay.status, replay.body)
	}
}

func TestRegistrationAndMeExposeEmailIdentity(t *testing.T) {
	pool := requireDatabase(t)
	env := newTestEnv(t, pool, nil)
	useRegistrationMode(t, pool, "open")
	suffix := randomSuffix(t)
	username := "reg" + suffix

	res := registerOpenRequest(t, env, username, "registration password 123")
	if res.status != http.StatusOK && res.status != http.StatusCreated {
		t.Fatalf("register status = %d (body %s)", res.status, res.body)
	}
	wantEmail := username + "@fde2e.com"
	if got := bodyAccount(t, res.body)["email"]; got != wantEmail {
		t.Errorf("registration account.email = %v, want %s", got, wantEmail)
	}
	var displayName, source string
	var primary bool
	if err := pool.QueryRow(context.Background(), `
		SELECT e.address, e.source, e.is_primary
		FROM account_emails e JOIN accounts a ON a.id = e.account_id
		WHERE a.username = $1`, username).Scan(&displayName, &source, &primary); err != nil {
		t.Fatalf("load registration email identity: %v", err)
	}
	if displayName != wantEmail || source != "registration" || !primary {
		t.Errorf("identity = {%s %s %v}, want {%s registration true}", displayName, source, primary, wantEmail)
	}

	me := env.do(t, http.MethodGet, "/api/auth/me", "", nil)
	if me.status != http.StatusOK {
		t.Fatalf("me status = %d (body %s)", me.status, me.body)
	}
	body := decode(t, me.body)
	if body["primaryEmail"] != wantEmail {
		t.Errorf("me primaryEmail = %v, want %s", body["primaryEmail"], wantEmail)
	}
	emails, ok := body["emails"].([]any)
	if !ok || len(emails) != 1 {
		t.Fatalf("me emails = %v, want one entry", body["emails"])
	}
	first, _ := emails[0].(map[string]any)
	if first["address"] != wantEmail || first["isPrimary"] != true || first["source"] != "registration" {
		t.Errorf("me email entry = %v", first)
	}
	if account, _ := body["account"].(map[string]any); account["email"] != wantEmail {
		t.Errorf("me account.email = %v, want %s", account["email"], wantEmail)
	}
}

func TestLoginIdentifierValidation(t *testing.T) {
	pool := requireDatabase(t)
	env := newTestEnv(t, pool, nil)

	empty := env.do(t, http.MethodPost, "/api/auth/login", `{}`, nil)
	if empty.status != http.StatusUnprocessableEntity {
		t.Fatalf("empty identifier status = %d, want 422 (body %s)", empty.status, empty.body)
	}
	malformed := env.do(t, http.MethodPost, "/api/auth/login",
		`{"identifier":"not-an-email@","password":"whatever password"}`, nil)
	if malformed.status != http.StatusBadRequest {
		t.Fatalf("malformed email status = %d, want 400 (body %s)", malformed.status, malformed.body)
	}
}

func TestEmailCodeRateLimitPersistsAcrossUnknownAddresses(t *testing.T) {
	pool := requireDatabase(t)
	mailer := &fakeSystemMailer{}
	env := newMailerEnv(t, pool, mailer)
	email := "limit" + randomSuffix(t) + "@fde2e.com"

	for i := 0; i < 5; i++ {
		res := env.do(t, http.MethodPost, "/api/auth/email/start",
			fmt.Sprintf(`{"email":%q}`, email), nil)
		if res.status != http.StatusAccepted {
			t.Fatalf("start %d status = %d (body %s)", i+1, res.status, res.body)
		}
	}
	last := env.do(t, http.MethodPost, "/api/auth/email/start",
		fmt.Sprintf(`{"email":%q}`, email), nil)
	if last.status != http.StatusTooManyRequests {
		t.Fatalf("6th start status = %d, want 429 (body %s)", last.status, last.body)
	}
	// One hour later the limiter window has passed (verified by deleting the
	// rows rather than sleeping).
	if _, err := pool.Exec(context.Background(),
		`DELETE FROM email_login_codes WHERE address = $1 AND created_at > now() - interval '1 hour'`, email); err != nil {
		t.Fatalf("clear rate rows: %v", err)
	}
	after := env.do(t, http.MethodPost, "/api/auth/email/start",
		fmt.Sprintf(`{"email":%q}`, email), nil)
	if after.status != http.StatusAccepted {
		t.Fatalf("post-window start status = %d, want 202 (body %s)", after.status, after.body)
	}
}

func TestEmailCodeExpiryRejected(t *testing.T) {
	pool := requireDatabase(t)
	mailer := &fakeSystemMailer{}
	env := newMailerEnv(t, pool, mailer)
	suffix := randomSuffix(t)
	username := "exp" + suffix
	accountID := seedAccount(t, pool, accountSeed{Username: username, Password: "expiry password 123"})
	email := username + "@fde2e.com"
	seedAccountEmail(t, pool, accountID, email, "mailbox", true)

	start := env.do(t, http.MethodPost, "/api/auth/email/start", fmt.Sprintf(`{"email":%q}`, email), nil)
	if start.status != http.StatusAccepted {
		t.Fatalf("start status = %d (body %s)", start.status, start.body)
	}
	code := mailer.lastCode(t)
	if _, err := pool.Exec(context.Background(), `
		UPDATE email_login_codes SET expires_at = now() - interval '1 second'
		WHERE address = $1 AND purpose = 'login'`, email); err != nil {
		t.Fatalf("expire code: %v", err)
	}
	verify := env.do(t, http.MethodPost, "/api/auth/email/verify",
		fmt.Sprintf(`{"email":%q,"code":%q}`, email, code), nil)
	if verify.status != http.StatusUnauthorized {
		t.Fatalf("expired code status = %d, want 401 (body %s)", verify.status, verify.body)
	}
	var reason string
	if err := pool.QueryRow(context.Background(), `
		SELECT meta->>'reason' FROM audit_events
		WHERE event_type = 'login.email.fail' AND actor_name = $1
		ORDER BY created_at DESC LIMIT 1`, email).Scan(&reason); err != nil {
		t.Fatalf("load expiry audit: %v", err)
	}
	if reason != "no_code" {
		t.Errorf("expired code reason = %q, want no_code", reason)
	}
}

func TestEmailCodeAttemptsExhausted(t *testing.T) {
	pool := requireDatabase(t)
	mailer := &fakeSystemMailer{}
	env := newMailerEnv(t, pool, mailer)
	suffix := randomSuffix(t)
	username := "att" + suffix
	accountID := seedAccount(t, pool, accountSeed{Username: username, Password: "attempts password 123"})
	email := username + "@fde2e.com"
	seedAccountEmail(t, pool, accountID, email, "mailbox", true)

	start := env.do(t, http.MethodPost, "/api/auth/email/start", fmt.Sprintf(`{"email":%q}`, email), nil)
	if start.status != http.StatusAccepted {
		t.Fatalf("start status = %d (body %s)", start.status, start.body)
	}
	code := mailer.lastCode(t)
	wrong := "000000"
	if wrong == code {
		wrong = "000001"
	}
	for i := 0; i < 5; i++ {
		res := env.do(t, http.MethodPost, "/api/auth/email/verify",
			fmt.Sprintf(`{"email":%q,"code":%q}`, email, wrong), nil)
		if res.status != http.StatusUnauthorized {
			t.Fatalf("attempt %d status = %d (body %s)", i+1, res.status, res.body)
		}
	}
	// The sixth attempt is rejected without another comparison; even the
	// correct code no longer works.
	correct := env.do(t, http.MethodPost, "/api/auth/email/verify",
		fmt.Sprintf(`{"email":%q,"code":%q}`, email, code), nil)
	if correct.status != http.StatusUnauthorized {
		t.Fatalf("correct code after exhaustion status = %d, want 401 (body %s)", correct.status, correct.body)
	}
	var attempts int
	if err := pool.QueryRow(context.Background(), `
		SELECT attempts FROM email_login_codes
		WHERE address = $1 AND purpose = 'login'
		ORDER BY created_at DESC LIMIT 1`, email).Scan(&attempts); err != nil {
		t.Fatalf("load attempts: %v", err)
	}
	if attempts != 5 {
		t.Errorf("attempts after exhaustion = %d, want 5", attempts)
	}
}

func TestEmailCodeExpiryClock(t *testing.T) {
	// Guards the documented 10-minute TTL at the message/DB boundary without
	// sleeping: the inserted row must carry a future expires_at near now()+10m.
	pool := requireDatabase(t)
	mailer := &fakeSystemMailer{}
	env := newMailerEnv(t, pool, mailer)
	email := "ttl" + randomSuffix(t) + "@fde2e.com"
	before := time.Now()
	res := env.do(t, http.MethodPost, "/api/auth/email/start", fmt.Sprintf(`{"email":%q}`, email), nil)
	if res.status != http.StatusAccepted {
		t.Fatalf("start status = %d (body %s)", res.status, res.body)
	}
	var expiresAt time.Time
	if err := pool.QueryRow(context.Background(), `
		SELECT expires_at FROM email_login_codes
		WHERE address = $1 ORDER BY created_at DESC LIMIT 1`, email).Scan(&expiresAt); err != nil {
		t.Fatalf("load expires_at: %v", err)
	}
	delta := expiresAt.Sub(before)
	if delta < 9*time.Minute || delta > 11*time.Minute {
		t.Errorf("code TTL = %v, want about 10 minutes", delta)
	}
}
