// Rate limiting for the mail administration write surface (change
// feat-hive-mail-hardening task 1.3). The limiter is the same bounded,
// concurrency-safe token bucket used by the OIDC protocol endpoints: Hive runs
// one API process per environment, and a distributed quota belongs to the
// edge. Reads are intentionally not limited here; they are cheap and already
// bounded by pagination.
package httpapi

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/jixoai/fde2e-hive/server/internal/apierr"
	"github.com/jixoai/fde2e-hive/server/internal/session"
)

const (
	// Mailbox creation and alias creation share one budget: both are
	// provisioning writes that call the mail engine. 30/min per admin+IP is
	// enough for onboarding batches yet caps a runaway script. The burst equals
	// the minute budget so a legitimate batch is not throttled midway through,
	// while the sustained rate remains 30/min.
	mailAdminWritePerMinute = 30
	mailAdminWriteBurst     = 30

	// Password resets are more sensitive (each returns a one-time secret or
	// changes a mailbox credential), so they get a tighter 10/min budget.
	// Burst equals the minute budget for the same reason: an admin handling a
	// short burst of tickets should not be blocked by the token bucket shape.
	mailAdminResetPerMinute = 10
	mailAdminResetBurst     = 10
)

// newMailAdminRateLimiters builds the two budgets. A nil limiter is tolerated
// by enforceMailAdminRateLimit so directly constructed api values in tests do
// not need to initialise them.
func newMailAdminRateLimiters() (write, reset *oidcRateLimiter) {
	return newOIDCRateLimiter(mailAdminWritePerMinute, mailAdminWriteBurst),
		newOIDCRateLimiter(mailAdminResetPerMinute, mailAdminResetBurst)
}

// enforceMailAdminRateLimit answers 429 with the shared E_RATE_LIMITED code, a
// readable Chinese sentence, and Retry-After. The key is the admin account plus
// the client IP: one admin behind a shared NAT cannot exhaust another admin's
// budget, and a single IP cannot multiply its budget by rotating admin
// accounts it does not own.
func (a *api) enforceMailAdminRateLimit(ctx context.Context, snap session.Snapshot, limiter *oidcRateLimiter, operation, action string) error {
	if limiter == nil {
		return nil
	}
	meta := requestMetaFrom(ctx)
	ip := ""
	if meta.IP != nil {
		ip = *meta.IP
	}
	allowed, wait := limiter.allow(mailAdminRateKey(snap.AccountID, ip))
	if allowed {
		return nil
	}
	seconds := int(wait / time.Second)
	if seconds < 1 {
		seconds = 1
	}
	// Log only identifiers needed to trace abuse; never request bodies or
	// credentials. This is deliberately a log line rather than an audit row so
	// a refusal flood cannot amplify into database writes.
	if a.logger != nil {
		a.logger.Warn("mail admin write rate limited",
			"account_id", snap.AccountID,
			"ip", ip,
			"operation", operation,
			"retry_after_seconds", seconds,
		)
	}
	apiErr := apierr.New(http.StatusTooManyRequests, apierr.CodeRateLimited, "邮件管理操作过于频繁，请稍后再试").
		WithHint(fmt.Sprintf("同一管理员与 IP 的%s操作有速率限制，请等待 %d 秒", action, seconds)).
		WithAction("请稍后重试")
	return huma.ErrorWithHeaders(apiErr, http.Header{"Retry-After": {strconv.Itoa(seconds)}})
}

// mailAdminRateKey partitions the budget by admin account and client IP, the
// key the change requires. The write and reset budgets are separate limiter
// instances, so the same key string in each map is independent.
func mailAdminRateKey(accountID, ip string) string {
	return rateLimitKey("mail-admin", accountID, ip)
}
