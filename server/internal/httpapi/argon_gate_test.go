package httpapi

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jixoai/fde2e-hive/server/internal/apierr"
	"github.com/jixoai/fde2e-hive/server/internal/auth"
	"github.com/jixoai/fde2e-hive/server/internal/db/sqlcgen"
	"github.com/jixoai/fde2e-hive/server/internal/session"
)

// Change fix-hive-argon2-gate: every request path that hashes or verifies an
// argon2 password must contend for api.passwordVerify. These tests hold the
// single slot and prove each newly wired handler answers the shared
// 429 E_RATE_LIMITED + Retry-After contract without performing any argon2
// work or database write. The wrappers injected below count real argon2 calls,
// so "no hash happened" is observed rather than inferred from the status code.

const argonGateTestAuthSecret = "argon-gate-test-auth-secret"

// argonGateTestAPI is an in-package api wired for argon2-gate tests: one slot,
// real queries/session manager, and injectable wrappers that count the argon2
// work actually performed and the peak in-flight count.
type argonGateTestAPI struct {
	*api
	hashCalls   atomic.Int64
	verifyCalls atomic.Int64
	inFlight    atomic.Int64
	peak        atomic.Int64
}

func newArgonGateTestAPI(t *testing.T, pool *pgxpool.Pool) *argonGateTestAPI {
	t.Helper()
	g := &argonGateTestAPI{api: &api{
		cfg:            Config{MailDomain: "fde2e.com", AuthSecret: argonGateTestAuthSecret},
		pool:           pool,
		queries:        sqlcgen.New(pool),
		sessions:       session.NewManager(pool, session.Config{TTL: time.Hour}),
		logger:         slog.New(slog.NewTextHandler(io.Discard, nil)),
		passwordVerify: make(chan struct{}, 1),
		mailDomain:     "fde2e.com",
	}}
	if cap(g.passwordVerify) != 1 {
		t.Fatalf("passwordVerify capacity = %d, want 1", cap(g.passwordVerify))
	}
	g.hashPasswordFn = func(password string) (string, error) {
		g.hashCalls.Add(1)
		g.observeStart()
		defer g.inFlight.Add(-1)
		return auth.HashPassword(password)
	}
	g.verifyPasswordFn = func(password, encoded string) (bool, error) {
		g.verifyCalls.Add(1)
		g.observeStart()
		defer g.inFlight.Add(-1)
		return auth.VerifyPassword(encoded, password)
	}
	return g
}

// observeStart widens the in-flight window and records its high-water mark.
func (g *argonGateTestAPI) observeStart() {
	n := g.inFlight.Add(1)
	for {
		peak := g.peak.Load()
		if n <= peak || g.peak.CompareAndSwap(peak, n) {
			return
		}
	}
}

// holdSlot simulates an in-flight request that owns the single argon2 slot.
// The cleanup releases it; tests assert len(g.passwordVerify) == 1 to prove
// the handler under test neither consumed nor leaked the test's token. The
// release is bounded so a leaking handler fails the test instead of hanging
// the suite.
func (g *argonGateTestAPI) holdSlot(t *testing.T) {
	t.Helper()
	g.passwordVerify <- struct{}{}
	t.Cleanup(func() {
		select {
		case <-g.passwordVerify:
		case <-time.After(time.Second):
			t.Errorf("handler never released the argon2 slot held by the test")
		}
	})
}

// argonGateSetRegistrationMode pins settings.auth.registration_mode for one
// test and restores the previous value afterwards.
func argonGateSetRegistrationMode(t *testing.T, pool *pgxpool.Pool, mode string) {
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

// gateTestAccountWithRole seeds an account and pins its stored role; the
// session snapshot used by the handler must agree with the row.
func gateTestAccountWithRole(t *testing.T, pool *pgxpool.Pool, username, password, role string) (accountID, encodedHash string) {
	t.Helper()
	accountID, encodedHash = seedGateTestAccount(t, pool, username, password)
	if role != "user" {
		if _, err := pool.Exec(context.Background(),
			`UPDATE accounts SET role = $2 WHERE id = $1::uuid`, accountID, role); err != nil {
			t.Fatalf("set account role %q: %v", role, err)
		}
	}
	return accountID, encodedHash
}

// argonGateSessionContext attaches a session snapshot and request meta so the
// handler's authorization and audit paths behave as in a real request.
func argonGateSessionContext(accountID, username, role string) context.Context {
	snap := session.Snapshot{
		AccountID: accountID,
		Account: session.Account{
			ID:        accountID,
			Username:  username,
			Realm:     "internal",
			ActorKind: "human",
			Role:      role,
			Status:    "active",
		},
	}
	ctx := withSession(context.Background(), snap)
	ip := "203.0.113.77"
	return withRequestMeta(ctx, requestMeta{IP: &ip})
}

// argonGateShortContext bounds the gate wait so an occupied slot answers
// quickly instead of waiting the full 10s budget.
func argonGateShortContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(ctx, 300*time.Millisecond)
}

func assertArgonGateBusy(t *testing.T, err error) {
	t.Helper()
	if err == nil {
		t.Fatal("request succeeded while the argon2 slot was occupied")
	}
	var apiErr *apierr.Error
	if !errors.As(err, &apiErr) {
		t.Fatalf("error = %v (%T), want *apierr.Error", err, err)
	}
	if apiErr.Status() != http.StatusTooManyRequests || apiErr.Code != apierr.CodeRateLimited {
		t.Fatalf("busy error = %d %s, want 429 %s", apiErr.Status(), apiErr.Code, apierr.CodeRateLimited)
	}
	var headersErr huma.HeadersError
	if !errors.As(err, &headersErr) {
		t.Fatalf("busy error does not implement huma.HeadersError: %T", err)
	}
	raw := headersErr.GetHeaders().Get("Retry-After")
	seconds, convErr := strconv.Atoi(raw)
	if convErr != nil || seconds < 1 {
		t.Fatalf("Retry-After = %q, want a positive integer", raw)
	}
}

// assertSlotStillHeldOnlyByTest fails when a handler consumed or leaked the
// test's token: after the handler returns exactly the held token remains.
func assertSlotStillHeldOnlyByTest(t *testing.T, g *argonGateTestAPI) {
	t.Helper()
	if held := len(g.passwordVerify); held != 1 {
		t.Fatalf("passwordVerify holds %d tokens after the busy handler, want exactly the test's 1", held)
	}
}

func argonGateAccountCount(t *testing.T, pool *pgxpool.Pool, username string) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(context.Background(),
		`SELECT count(*) FROM accounts WHERE username = $1`, username).Scan(&n); err != nil {
		t.Fatalf("count accounts for %s: %v", username, err)
	}
	return n
}

func argonGateAuditCount(t *testing.T, pool *pgxpool.Pool, accountID, eventType string) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(context.Background(),
		`SELECT count(*) FROM audit_events WHERE account_id = $1::uuid AND event_type = $2`,
		accountID, eventType).Scan(&n); err != nil {
		t.Fatalf("count %s audits: %v", eventType, err)
	}
	return n
}

func argonGateStoredHash(t *testing.T, pool *pgxpool.Pool, accountID string) string {
	t.Helper()
	var hash string
	if err := pool.QueryRow(context.Background(),
		`SELECT password_hash FROM credentials WHERE account_id = $1::uuid AND provider = 'password'`,
		accountID).Scan(&hash); err != nil {
		t.Fatalf("load credential for %s: %v", accountID, err)
	}
	return hash
}

// seedArgonGateResetCode inserts one unconsumed reset code for the account.
func seedArgonGateResetCode(t *testing.T, g *argonGateTestAPI, pool *pgxpool.Pool, accountID, email, code string) string {
	t.Helper()
	codeHash := g.hashEmailCode(emailCodePurposeReset, email, code)
	var id string
	if err := pool.QueryRow(context.Background(), `
		INSERT INTO email_login_codes (account_id, address, purpose, code_hash, expires_at)
		VALUES ($1::uuid, $2, 'reset', $3, now() + interval '10 minutes')
		RETURNING id::text`, accountID, email, codeHash).Scan(&id); err != nil {
		t.Fatalf("seed reset code: %v", err)
	}
	return id
}

func seedArgonGateInvite(t *testing.T, pool *pgxpool.Pool, code string) string {
	t.Helper()
	hint := code
	if len(hint) > 16 {
		hint = hint[len(hint)-16:]
	}
	var id string
	if err := pool.QueryRow(context.Background(), `
		INSERT INTO invite_registrations (code_hash, code_hint, max_uses, realm)
		VALUES ($1, $2, 1, 'external')
		RETURNING id::text`, authFlowInviteCodeHash(code), hint).Scan(&id); err != nil {
		t.Fatalf("seed invite: %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, _ = pool.Exec(ctx, `DELETE FROM invite_registrations WHERE id = $1::uuid`, id)
	})
	return id
}

// ---------------------------------------------------------------------------
// Per-handler gate coverage
// ---------------------------------------------------------------------------

// TestArgonGateRegisterOpenBusy covers the open-registration password hash.
func TestArgonGateRegisterOpenBusy(t *testing.T) {
	pool := requireGateTestDatabase(t)
	g := newArgonGateTestAPI(t, pool)
	argonGateSetRegistrationMode(t, pool, "open")
	g.holdSlot(t)

	username := "agopen" + gateTestSuffix(t)
	in := &authFlowRegisterOpenInput{}
	in.Body.Username = username
	in.Body.Password = "argon gate register 123"

	ctx, cancel := argonGateShortContext(context.Background())
	defer cancel()
	_, err := g.authFlowRegisterOpen(ctx, in)
	assertArgonGateBusy(t, err)
	if calls := g.hashCalls.Load(); calls != 0 {
		t.Fatalf("argon2 hashes = %d while the slot was held, want 0", calls)
	}
	if n := argonGateAccountCount(t, pool, username); n != 0 {
		t.Fatalf("register created %d accounts while busy, want 0", n)
	}
	assertSlotStillHeldOnlyByTest(t, g)
}

// TestArgonGateRegisterInviteBusy covers invite registration: the hash runs
// inside its transaction, so a busy slot must roll it back untouched.
func TestArgonGateRegisterInviteBusy(t *testing.T) {
	pool := requireGateTestDatabase(t)
	g := newArgonGateTestAPI(t, pool)
	argonGateSetRegistrationMode(t, pool, "invite")
	g.holdSlot(t)

	username := "aginvt" + gateTestSuffix(t)
	code := "HIVE-GATE-" + strings.ToUpper(gateTestSuffix(t))
	inviteID := seedArgonGateInvite(t, pool, code)

	in := &authFlowRegisterInviteRegistrationInput{}
	in.Body.Username = username
	in.Body.Password = "argon gate invite 123"
	in.Body.InviteCode = code

	ctx, cancel := argonGateShortContext(context.Background())
	defer cancel()
	_, err := g.authFlowRegisterInviteRegistration(ctx, in)
	assertArgonGateBusy(t, err)
	if calls := g.hashCalls.Load(); calls != 0 {
		t.Fatalf("argon2 hashes = %d while the slot was held, want 0", calls)
	}
	if n := argonGateAccountCount(t, pool, username); n != 0 {
		t.Fatalf("invite registration created %d accounts while busy, want 0", n)
	}
	var used int
	if err := pool.QueryRow(context.Background(),
		`SELECT used_count FROM invite_registrations WHERE id = $1::uuid`, inviteID).Scan(&used); err != nil {
		t.Fatalf("read invite used_count: %v", err)
	}
	if used != 0 {
		t.Fatalf("invite used_count = %d after a rolled-back redemption, want 0", used)
	}
	assertSlotStillHeldOnlyByTest(t, g)
}

// TestArgonGateChangePasswordBusy pins the reviewer finding: change-password
// verifies twice and hashes once; a busy slot must answer 429, never the
// "current password is incorrect" 401 or a silently skipped same-password
// comparison.
func TestArgonGateChangePasswordBusy(t *testing.T) {
	pool := requireGateTestDatabase(t)
	g := newArgonGateTestAPI(t, pool)
	g.holdSlot(t)

	username := "agchg" + gateTestSuffix(t)
	oldPassword := "argon gate old password 123"
	newPassword := "argon gate new password 123"
	accountID, _ := seedGateTestAccount(t, pool, username, oldPassword)
	before := argonGateStoredHash(t, pool, accountID)

	in := &authFlowChangePasswordInput{}
	in.Body.OldPassword = oldPassword
	in.Body.NewPassword = newPassword

	ctx, cancel := argonGateShortContext(argonGateSessionContext(accountID, username, "user"))
	defer cancel()
	_, err := g.authFlowChangePassword(ctx, in)
	assertArgonGateBusy(t, err)
	if err != nil {
		var apiErr *apierr.Error
		if errors.As(err, &apiErr) && apiErr.Code == apierr.CodeInvalidCredentials {
			t.Fatal("busy change-password degraded into E_INVALID_CREDENTIALS (401), want 429")
		}
	}
	if g.verifyCalls.Load() != 0 || g.hashCalls.Load() != 0 {
		t.Fatalf("argon2 work ran while the slot was held (verify=%d hash=%d), want 0/0",
			g.verifyCalls.Load(), g.hashCalls.Load())
	}
	if after := argonGateStoredHash(t, pool, accountID); after != before {
		t.Fatal("stored password hash changed while the slot was held")
	}
	if n := argonGateAuditCount(t, pool, accountID, "password.change"); n != 0 {
		t.Fatalf("password.change audits = %d while busy, want 0", n)
	}
	assertSlotStillHeldOnlyByTest(t, g)
}

// TestArgonGateChangePasswordSecondVerifyBusy covers the same-password guard:
// when the second verification reports a busy slot, the request must answer
// 429 and must not hash or write.
func TestArgonGateChangePasswordSecondVerifyBusy(t *testing.T) {
	pool := requireGateTestDatabase(t)
	g := newArgonGateTestAPI(t, pool)

	username := "agcp2" + gateTestSuffix(t)
	oldPassword := "argon gate second old 123"
	newPassword := "argon gate second new 123"
	accountID, encoded := seedGateTestAccount(t, pool, username, oldPassword)
	before := argonGateStoredHash(t, pool, accountID)

	var verifies atomic.Int64
	g.verifyPasswordFn = func(password, hash string) (bool, error) {
		verifies.Add(1)
		if verifies.Load() == 2 {
			// Simulate the slot going busy between the two verifications.
			return false, errPasswordVerifyBusy
		}
		return auth.VerifyPassword(hash, password)
	}

	in := &authFlowChangePasswordInput{}
	in.Body.OldPassword = oldPassword
	in.Body.NewPassword = newPassword
	_, err := g.authFlowChangePassword(argonGateSessionContext(accountID, username, "user"), in)
	assertArgonGateBusy(t, err)
	if got := verifies.Load(); got != 2 {
		t.Fatalf("verify calls = %d, want 2 (old password then same-password guard)", got)
	}
	if encoded == "" {
		t.Fatal("seed hash is empty")
	}
	if calls := g.hashCalls.Load(); calls != 0 {
		t.Fatalf("new-password hashes = %d after a busy second verify, want 0", calls)
	}
	if after := argonGateStoredHash(t, pool, accountID); after != before {
		t.Fatal("stored password hash changed after a busy second verify")
	}
	if n := argonGateAuditCount(t, pool, accountID, "password.change"); n != 0 {
		t.Fatalf("password.change audits = %d, want 0", n)
	}
}

// TestArgonGateEmailResetBusy covers the email-code password reset.
func TestArgonGateEmailResetBusy(t *testing.T) {
	pool := requireGateTestDatabase(t)
	g := newArgonGateTestAPI(t, pool)
	g.holdSlot(t)

	username := "agrst" + gateTestSuffix(t)
	oldPassword := "argon gate reset old 123"
	newPassword := "argon gate reset new 123"
	accountID, _ := seedGateTestAccount(t, pool, username, oldPassword)
	before := argonGateStoredHash(t, pool, accountID)
	email := username + "@fde2e.com"
	if _, err := pool.Exec(context.Background(), `
		INSERT INTO account_emails (account_id, address, source, is_primary, verified_at)
		VALUES ($1::uuid, $2, 'manual', true, now())`, accountID, email); err != nil {
		t.Fatalf("seed account email: %v", err)
	}
	codeID := seedArgonGateResetCode(t, g, pool, accountID, email, "123456")

	in := &passwordEmailVerifyInput{}
	in.Body.Email = email
	in.Body.Code = "123456"
	in.Body.NewPassword = newPassword

	ctx, cancel := argonGateShortContext(argonGateSessionContext(accountID, username, "user"))
	defer cancel()
	_, err := g.authPasswordEmailVerify(ctx, in)
	assertArgonGateBusy(t, err)
	if calls := g.hashCalls.Load(); calls != 0 {
		t.Fatalf("argon2 hashes = %d while the slot was held, want 0", calls)
	}
	if after := argonGateStoredHash(t, pool, accountID); after != before {
		t.Fatal("stored password hash changed while the slot was held")
	}
	var consumed bool
	var attempts int
	if err := pool.QueryRow(context.Background(),
		`SELECT consumed_at IS NOT NULL, attempts FROM email_login_codes WHERE id = $1::uuid`,
		codeID).Scan(&consumed, &attempts); err != nil {
		t.Fatalf("read reset code: %v", err)
	}
	if consumed || attempts != 0 {
		t.Fatalf("reset code changed while busy (consumed=%v attempts=%d), want untouched", consumed, attempts)
	}
	assertSlotStillHeldOnlyByTest(t, g)
}

// TestArgonGateAdminCreateBusy covers admin account creation.
func TestArgonGateAdminCreateBusy(t *testing.T) {
	pool := requireGateTestDatabase(t)
	g := newArgonGateTestAPI(t, pool)
	g.holdSlot(t)

	adminName := "agadm" + gateTestSuffix(t)
	adminID, _ := gateTestAccountWithRole(t, pool, adminName, "argon gate admin 123", "admin")

	username := "agnew" + gateTestSuffix(t)
	in := &adminCreateAccountInput{}
	in.Body.Username = username
	password := "argon gate created 123"
	in.Body.Password = &password

	ctx, cancel := argonGateShortContext(argonGateSessionContext(adminID, adminName, "admin"))
	defer cancel()
	_, err := g.adminCreateAccount(ctx, in)
	assertArgonGateBusy(t, err)
	if calls := g.hashCalls.Load(); calls != 0 {
		t.Fatalf("argon2 hashes = %d while the slot was held, want 0", calls)
	}
	if n := argonGateAccountCount(t, pool, username); n != 0 {
		t.Fatalf("admin create inserted %d accounts while busy, want 0", n)
	}
	if n := argonGateAuditCount(t, pool, adminID, "register.internal"); n != 0 {
		t.Fatalf("register.internal audits = %d while busy, want 0", n)
	}
	assertSlotStillHeldOnlyByTest(t, g)
}

// TestArgonGateAdminResetBusy covers the admin initial-password reset.
func TestArgonGateAdminResetBusy(t *testing.T) {
	pool := requireGateTestDatabase(t)
	g := newArgonGateTestAPI(t, pool)
	g.holdSlot(t)

	adminName := "agadr" + gateTestSuffix(t)
	adminID, _ := gateTestAccountWithRole(t, pool, adminName, "argon gate admin 124", "admin")
	targetName := "agtgt" + gateTestSuffix(t)
	targetID, _ := seedGateTestAccount(t, pool, targetName, "argon gate target 123")
	before := argonGateStoredHash(t, pool, targetID)

	in := &adminResetInitialPasswordInput{ID: targetID}
	ctx, cancel := argonGateShortContext(argonGateSessionContext(adminID, adminName, "admin"))
	defer cancel()
	_, err := g.adminResetInitialPassword(ctx, in)
	assertArgonGateBusy(t, err)
	if calls := g.hashCalls.Load(); calls != 0 {
		t.Fatalf("argon2 hashes = %d while the slot was held, want 0", calls)
	}
	if after := argonGateStoredHash(t, pool, targetID); after != before {
		t.Fatal("admin reset rotated the credential while the slot was held")
	}
	if n := argonGateAuditCount(t, pool, targetID, "password.reset"); n != 0 {
		t.Fatalf("password.reset audits = %d while busy, want 0", n)
	}
	assertSlotStillHeldOnlyByTest(t, g)
}

// TestArgonGateAdminCreateAccountBusy covers admin account creation.
func TestArgonGateAdminCreateAccountBusy(t *testing.T) {
	pool := requireGateTestDatabase(t)
	g := newArgonGateTestAPI(t, pool)
	g.holdSlot(t)

	adminName := "agpar" + gateTestSuffix(t)
	adminID, _ := gateTestAccountWithRole(t, pool, adminName, "argon gate admin 123", "admin")

	newName := "agnew" + gateTestSuffix(t)
	in := &adminCreateAccountInput{}
	in.Body.Username = newName
	password := "argon gate new 123"
	in.Body.Password = &password

	ctx, cancel := argonGateShortContext(argonGateSessionContext(adminID, adminName, "admin"))
	defer cancel()
	_, err := g.adminCreateAccount(ctx, in)
	assertArgonGateBusy(t, err)
	if calls := g.hashCalls.Load(); calls != 0 {
		t.Fatalf("argon2 hashes = %d while the slot was held, want 0", calls)
	}
	if n := argonGateAccountCount(t, pool, newName); n != 0 {
		t.Fatalf("admin account create inserted %d accounts while busy, want 0", n)
	}
	assertSlotStillHeldOnlyByTest(t, g)
}

// ---------------------------------------------------------------------------
// Concurrency
// ---------------------------------------------------------------------------

// TestArgonGateConcurrentWritesSerialise drives registration, self-service
// change and admin reset at once and asserts the peak in-flight argon2 count
// never exceeds the gate capacity. Run with -race.
func TestArgonGateConcurrentWritesSerialise(t *testing.T) {
	pool := requireGateTestDatabase(t)
	g := newArgonGateTestAPI(t, pool)
	argonGateSetRegistrationMode(t, pool, "open")

	adminName := "agconc" + gateTestSuffix(t)
	adminID, _ := gateTestAccountWithRole(t, pool, adminName, "argon gate admin conc 123", "admin")

	type changeCase struct {
		accountID string
		username  string
		oldPass   string
		newPass   string
	}
	changes := make([]changeCase, 0, 3)
	for i := 0; i < 3; i++ {
		username := "agcc" + strconv.Itoa(i) + gateTestSuffix(t)
		oldPass := "argon gate conc old " + strconv.Itoa(i) + " 123"
		newPass := "argon gate conc new " + strconv.Itoa(i) + " 123"
		accountID, _ := seedGateTestAccount(t, pool, username, oldPass)
		changes = append(changes, changeCase{accountID: accountID, username: username, oldPass: oldPass, newPass: newPass})
	}

	resets := make([]string, 0, 2)
	for i := 0; i < 2; i++ {
		username := "agrt" + strconv.Itoa(i) + gateTestSuffix(t)
		accountID, _ := seedGateTestAccount(t, pool, username, "argon gate reset conc "+strconv.Itoa(i)+" 123")
		resets = append(resets, accountID)
	}

	registers := make([]string, 0, 3)
	for i := 0; i < 3; i++ {
		registers = append(registers, "agrg"+strconv.Itoa(i)+gateTestSuffix(t))
	}

	const requests = 8 // 3 registers + 3 changes + 2 admin resets
	// Expected observed argon2 work: 3 registrations hash once, each change
	// verifies twice and hashes once, each admin reset hashes once.
	const wantHashCalls = 3 + 3 + 2
	const wantVerifyCalls = 3 * 2
	var wg sync.WaitGroup
	results := make(chan error, requests)

	// Every request gets its own bounded context: one argon2 takes ~19 MiB at
	// capacity 1, so serialisation plus the 30s budget must be plenty.
	reqCtx := func() (context.Context, context.CancelFunc) {
		return context.WithTimeout(context.Background(), 30*time.Second)
	}

	wg.Add(requests)
	for _, username := range registers {
		username := username
		go func() {
			defer wg.Done()
			ctx, cancel := reqCtx()
			defer cancel()
			in := &authFlowRegisterOpenInput{}
			in.Body.Username = username
			in.Body.Password = "argon gate conc register 123"
			_, err := g.authFlowRegisterOpen(ctx, in)
			results <- err
		}()
	}
	for _, c := range changes {
		c := c
		go func() {
			defer wg.Done()
			base := argonGateSessionContext(c.accountID, c.username, "user")
			ctx, cancel := context.WithTimeout(base, 30*time.Second)
			defer cancel()
			in := &authFlowChangePasswordInput{}
			in.Body.OldPassword = c.oldPass
			in.Body.NewPassword = c.newPass
			_, err := g.authFlowChangePassword(ctx, in)
			results <- err
		}()
	}
	for _, targetID := range resets {
		targetID := targetID
		go func() {
			defer wg.Done()
			base := argonGateSessionContext(adminID, adminName, "admin")
			ctx, cancel := context.WithTimeout(base, 30*time.Second)
			defer cancel()
			in := &adminResetInitialPasswordInput{ID: targetID}
			_, err := g.adminResetInitialPassword(ctx, in)
			results <- err
		}()
	}

	wg.Wait()
	close(results)
	for err := range results {
		if err != nil {
			t.Fatalf("concurrent request failed instead of queueing: %v", err)
		}
	}

	if peak, capacity := g.peak.Load(), int64(cap(g.passwordVerify)); peak > capacity {
		t.Fatalf("peak in-flight argon2 = %d, exceeds gate capacity %d", peak, capacity)
	}
	if peak := g.peak.Load(); peak != 1 {
		t.Fatalf("peak in-flight argon2 = %d, want 1 (requests must serialise)", peak)
	}
	// Exact call counts prove every request reached argon2 through the gate:
	// a bypassed hash would show up as extra work, a dropped one as missing.
	if got := g.hashCalls.Load(); got != wantHashCalls {
		t.Fatalf("gated hashes = %d, want %d (3 register + 3 change + 2 reset)", got, wantHashCalls)
	}
	if got := g.verifyCalls.Load(); got != wantVerifyCalls {
		t.Fatalf("gated verifications = %d, want %d (2 per password change)", got, wantVerifyCalls)
	}
	if held := len(g.passwordVerify); held != 0 {
		t.Fatalf("passwordVerify holds %d tokens after all requests finished, want 0", held)
	}
}
