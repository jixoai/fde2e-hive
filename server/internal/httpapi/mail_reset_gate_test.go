package httpapi

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"log/slog"
	"os"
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
	"github.com/jixoai/fde2e-hive/server/internal/db"
	"github.com/jixoai/fde2e-hive/server/internal/db/sqlcgen"
	"github.com/jixoai/fde2e-hive/server/internal/mail"
	"github.com/jixoai/fde2e-hive/server/internal/session"
)

// TestMailResetContendsWithPasswordVerifyGate holds the shared argon2 slot
// (standing in for a login in flight) and proves the self-reset returns the
// bounded busy 429 with Retry-After instead of entering argon2 or the engine.
func TestMailResetContendsWithPasswordVerifyGate(t *testing.T) {
	pool := requireGateTestDatabase(t)
	engine := &gateTestMailEngine{}
	svc := newGateTestMailService(t, pool, engine)
	username := "gate" + gateTestSuffix(t)
	password := "gate reset password 123"
	accountID, _ := seedGateTestAccount(t, pool, username, password)
	seedGateTestMailbox(t, pool, svc, accountID, "pending-"+gateTestSuffix(t))

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	a := &api{
		pool:           pool,
		queries:        sqlcgen.New(pool),
		mail:           svc,
		logger:         logger,
		passwordVerify: make(chan struct{}, 1),
	}
	a.passwordVerify <- struct{}{} // a logging-in request owns the slot
	defer func() { <-a.passwordVerify }()

	ctx := gateTestContext(accountID, username)
	shortCtx, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
	defer cancel()
	in := &mailResetPasswordInput{}
	in.Body.CurrentPassword = password
	in.Body.Mode = "random"

	start := time.Now()
	_, err := a.mailResetOwnPassword(shortCtx, in)
	if err == nil {
		t.Fatal("reset succeeded while the argon2 slot was held")
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("busy reset took %v, want the bounded wait (not 10s)", elapsed)
	}
	var apiErr *apierr.Error
	if !errors.As(err, &apiErr) {
		t.Fatalf("reset error = %v (%T), want *apierr.Error", err, err)
	}
	if apiErr.Status() != 429 || apiErr.Code != apierr.CodeRateLimited {
		t.Fatalf("reset busy = %d %s, want 429 %s", apiErr.Status(), apiErr.Code, apierr.CodeRateLimited)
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
	if calls := engine.calls.Load(); calls != 0 {
		t.Fatalf("reset touched the mail engine %d times while busy", calls)
	}
}

// TestMailResetReleasesPasswordVerifyGate blocks the reset inside the mail
// engine (after its argon2 check) and proves a login-style verification can
// still use the slot: the gate covers only the hash, not the DB/engine work.
func TestMailResetReleasesPasswordVerifyGate(t *testing.T) {
	pool := requireGateTestDatabase(t)
	engine := &gateTestMailEngine{
		entered: make(chan struct{}),
		release: make(chan struct{}),
	}
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(engine.release) }) }
	defer release()

	svc := newGateTestMailService(t, pool, engine)
	username := "gate" + gateTestSuffix(t)
	password := "gate release password 123"
	accountID, encoded := seedGateTestAccount(t, pool, username, password)
	seedGateTestMailbox(t, pool, svc, accountID, "provider-"+gateTestSuffix(t))

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	a := &api{
		pool:           pool,
		queries:        sqlcgen.New(pool),
		mail:           svc,
		logger:         logger,
		passwordVerify: make(chan struct{}, 1),
	}
	ctx := gateTestContext(accountID, username)
	in := &mailResetPasswordInput{}
	in.Body.CurrentPassword = password
	in.Body.Mode = "random"

	result := make(chan error, 1)
	go func() {
		_, err := a.mailResetOwnPassword(ctx, in)
		result <- err
	}()

	select {
	case <-engine.entered:
	case <-time.After(10 * time.Second):
		t.Fatal("reset never reached the mail engine")
	}
	if calls := engine.calls.Load(); calls != 1 {
		t.Fatalf("engine calls = %d, want the reset's password write", calls)
	}

	// A login-style verification must acquire the slot while the reset is
	// parked in the engine. A 2s budget is generous for one argon2 hash.
	verifyCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	valid, err := a.verifyPassword(verifyCtx, password, encoded)
	if err != nil {
		t.Fatalf("verifyPassword while reset is in the engine: %v", err)
	}
	if !valid {
		t.Fatal("verifyPassword rejected the known password")
	}
	if !gateFree(a) {
		t.Error("passwordVerify slot is still held after the reset hash check")
	}

	release()
	select {
	case err := <-result:
		if err != nil {
			t.Fatalf("reset failed: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("reset did not finish after releasing the engine")
	}
	if !gateFree(a) {
		t.Error("passwordVerify slot leaked after the reset finished")
	}
}

// gateTestMailEngine blocks SetAccountPassword so a test can observe the reset
// after verification but before its DB/audit tail. Other Engine methods are
// never exercised by these tests; a panic from the nil embedded interface
// would expose an unexpected call.
type gateTestMailEngine struct {
	mail.Engine
	calls   atomic.Int64
	entered chan struct{}
	release chan struct{}
	once    sync.Once
}

func (e *gateTestMailEngine) SetAccountPassword(context.Context, string, string) error {
	e.calls.Add(1)
	if e.entered == nil {
		return nil
	}
	e.once.Do(func() { close(e.entered) })
	<-e.release
	return nil
}

func gateFree(a *api) bool {
	select {
	case a.passwordVerify <- struct{}{}:
		<-a.passwordVerify
		return true
	default:
		return false
	}
}

func newGateTestMailService(t *testing.T, pool *pgxpool.Pool, engine mail.Engine) *mail.Service {
	t.Helper()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	svc := mail.New(pool, mail.Config{
		Enabled:           true,
		EngineURL:         "http://fake",
		AdminPassword:     "test-only",
		Domain:            "fde2e.com",
		DefaultQuotaBytes: 512 << 20,
		MaxQuotaBytes:     2 << 30,
	}, engine, logger)
	if !svc.Enabled() {
		t.Fatal("gate test mail service is not enabled")
	}
	return svc
}

func seedGateTestMailbox(t *testing.T, pool *pgxpool.Pool, svc *mail.Service, accountID, providerID string) *mail.Mailbox {
	t.Helper()
	ctx := context.Background()
	actor := mail.Actor{AccountID: &accountID, Name: "gate-test"}
	mailbox, err := svc.CreateMailbox(ctx, mail.CreateMailboxParams{
		OwnerType:      "account",
		OwnerAccountID: &accountID,
		CreatedBy:      &accountID,
		Actor:          actor,
	})
	if err != nil {
		t.Fatalf("create mailbox: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		UPDATE mailboxes SET status='active', provider_account_id=$2, updated_at=now()
		WHERE id=$1::uuid`, mailbox.ID, providerID); err != nil {
		t.Fatalf("activate mailbox: %v", err)
	}
	t.Cleanup(func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, _ = pool.Exec(cleanupCtx,
			`DELETE FROM mail_addresses WHERE owner_kind='mailbox' AND owner_id=$1::uuid`, mailbox.ID)
	})
	return mailbox
}

func gateTestContext(accountID, username string) context.Context {
	snap := session.Snapshot{
		AccountID: accountID,
		Account: session.Account{
			ID:        accountID,
			Username:  username,
			Realm:     "internal",
			ActorKind: "human",
			Role:      "user",
			Status:    "active",
		},
	}
	ctx := withSession(context.Background(), snap)
	ip := "203.0.113.40"
	return withRequestMeta(ctx, requestMeta{IP: &ip})
}

func seedGateTestAccount(t *testing.T, pool *pgxpool.Pool, username, password string) (accountID, encodedHash string) {
	t.Helper()
	ctx := context.Background()
	hash, err := auth.HashPassword(password)
	if err != nil {
		t.Fatalf("hash password: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO accounts (username, display_name, realm, actor_kind, role, status,
		                      must_change_password, created_via)
		VALUES ($1, $1, 'internal', 'human', 'user', 'active', false, 'internal')
		RETURNING id::text`, username).Scan(&accountID); err != nil {
		t.Fatalf("insert gate account: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO credentials (account_id, provider, password_hash)
		VALUES ($1::uuid, 'password', $2)`, accountID, hash); err != nil {
		t.Fatalf("insert gate credential: %v", err)
	}
	t.Cleanup(func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_, _ = pool.Exec(cleanupCtx, `DELETE FROM audit_events WHERE account_id=$1::uuid`, accountID)
		_, _ = pool.Exec(cleanupCtx, `DELETE FROM mailboxes WHERE owner_account_id=$1::uuid`, accountID)
		_, _ = pool.Exec(cleanupCtx, `DELETE FROM accounts WHERE id=$1::uuid`, accountID)
	})
	return accountID, hash
}

func gateTestSuffix(t *testing.T) string {
	t.Helper()
	buf := make([]byte, 4)
	if _, err := rand.Read(buf); err != nil {
		t.Fatalf("read random: %v", err)
	}
	return hex.EncodeToString(buf)
}

// requireGateTestDatabase mirrors the external test harness for in-package
// tests that need both a real database and access to the unexported argon2
// gate. An explicit TEST_DATABASE_URL makes unreachability fatal; otherwise
// the test skips like the rest of the DB-backed suite.
func requireGateTestDatabase(t *testing.T) *pgxpool.Pool {
	t.Helper()
	url := strings.TrimSpace(os.Getenv("TEST_DATABASE_URL"))
	explicit := url != ""
	if url == "" {
		url = "postgres://hive:hive@127.0.0.1:15432/hive_go_dev"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	pool, err := db.Open(ctx, db.Options{URL: url, MaxConns: 4, ApplicationName: "hive-httpapi-gate-test"})
	if err != nil {
		if explicit {
			t.Fatalf("TEST_DATABASE_URL is set but the database is unreachable: %v", err)
		}
		t.Skipf("gate tests skipped: cannot reach %s (%v)", url, err)
	}
	t.Cleanup(pool.Close)
	migrateCtx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if _, err := db.Migrate(migrateCtx, url); err != nil {
		t.Fatalf("migrate gate test database: %v", err)
	}
	return pool
}
