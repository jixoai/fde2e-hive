package httpapi

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jixoai/fde2e-hive/server/internal/apierr"
	"github.com/jixoai/fde2e-hive/server/internal/mail"
	"github.com/jixoai/fde2e-hive/server/internal/session"
)

// TestMailAdminRateLimiterRefill pins the configured write budget: the burst
// passes, the next call is refused with a positive Retry-After, and time
// refills the bucket.
func TestMailAdminRateLimiterRefill(t *testing.T) {
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	limiter := newOIDCRateLimiter(mailAdminWritePerMinute, mailAdminWriteBurst)
	limiter.now = func() time.Time { return now }
	key := mailAdminRateKey("admin-1", "203.0.113.10")

	for i := 0; i < mailAdminWriteBurst; i++ {
		if ok, _ := limiter.allow(key); !ok {
			t.Fatalf("burst call %d refused", i+1)
		}
	}
	ok, wait := limiter.allow(key)
	if ok {
		t.Fatal("call beyond burst was allowed")
	}
	// 30/min => one token every two seconds.
	if wait <= 0 || wait > 2*time.Second {
		t.Fatalf("retry wait = %v, want (0,2s]", wait)
	}

	now = now.Add(2 * time.Second)
	if ok, _ := limiter.allow(key); !ok {
		t.Fatal("refilled token was refused")
	}
}

// TestMailAdminRateLimiterConcurrentBurst proves the limiter is safe under
// concurrent callers and never admits more than the burst for one key.
func TestMailAdminRateLimiterConcurrentBurst(t *testing.T) {
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	limiter := newOIDCRateLimiter(mailAdminWritePerMinute, mailAdminWriteBurst)
	limiter.now = func() time.Time { return now }
	key := mailAdminRateKey("admin-1", "203.0.113.10")

	const callers = 120
	var allowed atomic.Int64
	var wg sync.WaitGroup
	wg.Add(callers)
	for i := 0; i < callers; i++ {
		go func() {
			defer wg.Done()
			if ok, _ := limiter.allow(key); ok {
				allowed.Add(1)
			}
		}()
	}
	wg.Wait()

	if got := allowed.Load(); got != int64(mailAdminWriteBurst) {
		t.Fatalf("concurrent allowed = %d, want exactly burst %d", got, mailAdminWriteBurst)
	}
}

// TestMailAdminRateLimiterBoundsBucketMap proves the keyed map cannot grow
// without bound: at capacity a new key is refused, and an idle sweep reclaims
// entries once the horizon passes.
func TestMailAdminRateLimiterBoundsBucketMap(t *testing.T) {
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	limiter := newOIDCRateLimiter(mailAdminWritePerMinute, mailAdminWriteBurst)
	limiter.now = func() time.Time { return now }

	for i := 0; i < rateLimitMaxBuckets; i++ {
		if ok, _ := limiter.allow("key-" + strconv.Itoa(i)); !ok {
			t.Fatalf("bucket %d refused before capacity", i)
		}
	}
	if got := len(limiter.buckets); got != rateLimitMaxBuckets {
		t.Fatalf("bucket count = %d, want %d", got, rateLimitMaxBuckets)
	}
	ok, wait := limiter.allow("one-key-too-many")
	if ok {
		t.Fatal("new key was admitted beyond the bucket capacity")
	}
	if wait < time.Second {
		t.Fatalf("capacity refusal wait = %v, want a positive hint", wait)
	}
	if got := len(limiter.buckets); got != rateLimitMaxBuckets {
		t.Fatalf("bucket count grew to %d under capacity pressure", got)
	}

	now = now.Add(rateLimitIdleHorizon + time.Minute)
	if ok, _ := limiter.allow("after-idle-sweep"); !ok {
		t.Fatal("new key refused after idle sweep")
	}
	if got := len(limiter.buckets); got != 1 {
		t.Fatalf("bucket count after sweep = %d, want 1", got)
	}
}

// TestMailAdminRateKeyPartitions proves the admin account and IP both
// partition the budget and the key is stable for the same pair.
func TestMailAdminRateKeyPartitions(t *testing.T) {
	base := mailAdminRateKey("admin-1", "203.0.113.10")
	if base == mailAdminRateKey("admin-2", "203.0.113.10") {
		t.Error("different admins share a key")
	}
	if base == mailAdminRateKey("admin-1", "203.0.113.11") {
		t.Error("different IPs share a key")
	}
	if base != mailAdminRateKey("admin-1", "203.0.113.10") {
		t.Error("key is not stable for the same admin+IP")
	}
}

// rateLimitMailEngine satisfies mail.Engine without network access. The nil
// embedded interface makes any actual engine call panic, so a regression that
// writes before the rate limit fails loudly instead of silently succeeding.
type rateLimitMailEngine struct{ mail.Engine }

func newMailAdminRateLimitTestAPI(t *testing.T) *api {
	t.Helper()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	svc := mail.New(&pgxpool.Pool{}, mail.Config{
		Enabled:       true,
		EngineURL:     "http://fake",
		AdminPassword: "test-only",
		Domain:        "fde2e.com",
	}, rateLimitMailEngine{}, logger)
	if !svc.Enabled() {
		t.Fatal("test mail service is not enabled")
	}
	write, reset := newMailAdminRateLimiters()
	return &api{
		mail:                  svc,
		logger:                logger,
		mailAdminWriteLimiter: write,
		mailAdminResetLimiter: reset,
	}
}

func mailAdminTestContext(accountID, role, authSource string, scopes []string, ip string) context.Context {
	snap := session.Snapshot{
		AccountID:   accountID,
		AuthSource:  authSource,
		TokenScopes: scopes,
		Account: session.Account{
			ID:       accountID,
			Username: accountID,
			Role:     role,
			Status:   "active",
		},
	}
	ctx := withSession(context.Background(), snap)
	return withRequestMeta(ctx, requestMeta{IP: &ip})
}

// TestMailAdminWriteHandlersReturn429 covers all three hardened handlers: the
// first request reaches validation (400), which proves the limiter consumed a
// token, and the next request is refused with E_RATE_LIMITED + Retry-After
// before validation/DB/engine work.
func TestMailAdminWriteHandlersReturn429(t *testing.T) {
	owner := "not-a-uuid"

	cases := []struct {
		name  string
		reset bool
		call  func(*api, context.Context) error
	}{
		{
			name: "create-mailbox",
			call: func(a *api, ctx context.Context) error {
				in := &adminMailboxCreateInput{}
				in.Body.OwnerType = "account"
				in.Body.OwnerAccountID = &owner
				_, err := a.adminCreateMailbox(ctx, in)
				return err
			},
		},
		{
			name: "create-alias",
			call: func(a *api, ctx context.Context) error {
				in := &adminAliasCreateInput{}
				in.Body.MailboxID = "not-a-uuid"
				in.Body.Address = "alias"
				_, err := a.adminCreateAlias(ctx, in)
				return err
			},
		},
		{
			name:  "reset-password",
			reset: true,
			call: func(a *api, ctx context.Context) error {
				_, err := a.adminResetMailboxPassword(ctx, &adminMailboxPasswordResetInput{ID: "not-a-uuid"})
				return err
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a := newMailAdminRateLimitTestAPI(t)
			// A single-token budget keeps the test deterministic and does not
			// depend on wall-clock refill.
			single := newOIDCRateLimiter(1, 1)
			if tc.reset {
				a.mailAdminResetLimiter = single
			} else {
				a.mailAdminWriteLimiter = single
			}
			ctx := mailAdminTestContext("admin-1", "admin", session.AuthSourceSession, nil, "203.0.113.20")

			if err := tc.call(a, ctx); err == nil {
				t.Fatal("first request unexpectedly succeeded")
			} else if got := statusOf(t, err); got != http.StatusBadRequest {
				t.Fatalf("first request status = %d, want 400 (limiter should pass)", got)
			}

			err := tc.call(a, ctx)
			if err == nil {
				t.Fatal("second request was not rate limited")
			}
			if got := statusOf(t, err); got != http.StatusTooManyRequests {
				t.Fatalf("second request status = %d, want 429", got)
			}
			var apiErr *apierr.Error
			if !errors.As(err, &apiErr) {
				t.Fatalf("second request error type = %T, want *apierr.Error", err)
			}
			if apiErr.Code != apierr.CodeRateLimited {
				t.Fatalf("second request code = %s, want %s", apiErr.Code, apierr.CodeRateLimited)
			}
			if apiErr.Message == "" {
				t.Error("rate-limit response message is empty")
			}
			var headersErr huma.HeadersError
			if !errors.As(err, &headersErr) {
				t.Fatalf("rate-limit error does not implement huma.HeadersError: %T", err)
			}
			raw := headersErr.GetHeaders().Get("Retry-After")
			seconds, convErr := strconv.Atoi(raw)
			if convErr != nil || seconds < 1 {
				t.Fatalf("Retry-After = %q, want a positive integer", raw)
			}
		})
	}
}

// TestMailAdminRateLimitRunsAfterAuth proves permission and scope failures are
// decided before the budget is consumed: an exhausted user/token budget still
// yields 403, and a fresh admin context is not affected.
func TestMailAdminRateLimitRunsAfterAuth(t *testing.T) {
	owner := "not-a-uuid"
	newInput := func() *adminMailboxCreateInput {
		in := &adminMailboxCreateInput{}
		in.Body.OwnerType = "account"
		in.Body.OwnerAccountID = &owner
		return in
	}

	a := newMailAdminRateLimitTestAPI(t)
	// One token per key; exhaust the caller's own key first.
	a.mailAdminWriteLimiter = newOIDCRateLimiter(30, 1)
	userCtx := mailAdminTestContext("user-1", "user", session.AuthSourceSession, nil, "198.51.100.7")
	if ok, _ := a.mailAdminWriteLimiter.allow(mailAdminRateKey("user-1", "198.51.100.7")); !ok {
		t.Fatal("failed to pre-exhaust the user budget")
	}
	if _, err := a.adminCreateMailbox(userCtx, newInput()); err == nil {
		t.Fatal("non-admin request succeeded")
	} else if got := statusOf(t, err); got != http.StatusForbidden {
		t.Fatalf("non-admin status = %d, want 403 (permission must precede the limiter)", got)
	}

	tokenCtx := mailAdminTestContext("admin-2", "admin", session.AuthSourceToken, []string{"mail:read"}, "198.51.100.8")
	if ok, _ := a.mailAdminWriteLimiter.allow(mailAdminRateKey("admin-2", "198.51.100.8")); !ok {
		t.Fatal("failed to pre-exhaust the token budget")
	}
	if _, err := a.adminCreateMailbox(tokenCtx, newInput()); err == nil {
		t.Fatal("scope-less token request succeeded")
	} else if got := statusOf(t, err); got != http.StatusForbidden {
		t.Fatalf("scope-less token status = %d, want 403 (scope must precede the limiter)", got)
	}

	// A different admin+IP still has its budget: the request passes the limiter
	// and is rejected only by input validation.
	adminCtx := mailAdminTestContext("admin-3", "admin", session.AuthSourceSession, nil, "198.51.100.9")
	if _, err := a.adminCreateMailbox(adminCtx, newInput()); err == nil {
		t.Fatal("fresh admin request unexpectedly succeeded")
	} else if got := statusOf(t, err); got != http.StatusBadRequest {
		t.Fatalf("fresh admin status = %d, want 400 (budget must be independent)", got)
	}
}

func statusOf(t *testing.T, err error) int {
	t.Helper()
	var apiErr *apierr.Error
	if errors.As(err, &apiErr) {
		return apiErr.Status()
	}
	t.Fatalf("error = %v (%T), want *apierr.Error", err, err)
	return 0
}
