// Rate limiting for the OIDC protocol endpoints (change feat-hive-oidc-provider
// task 3.6): authorize/token/revoke are limited per client+IP, consent writes
// per account+IP. The limiter is in-process and memory-bounded: Hive runs a
// single API process per environment, and a distributed quota belongs to the
// edge, not to the protocol implementation.
package httpapi

import (
	"net/http"
	"strconv"
	"sync"
	"time"

	"golang.org/x/time/rate"
)

// OIDCRateLimitConfig configures the protocol endpoint budgets. Zero values
// take the production defaults.
type OIDCRateLimitConfig struct {
	AuthorizePerMinute  int
	TokenPerMinute      int
	ManagementPerMinute int
	Burst               int
}

func (c OIDCRateLimitConfig) withDefaults() OIDCRateLimitConfig {
	out := c
	if out.AuthorizePerMinute <= 0 {
		out.AuthorizePerMinute = 30
	}
	if out.TokenPerMinute <= 0 {
		out.TokenPerMinute = 120
	}
	if out.ManagementPerMinute <= 0 {
		out.ManagementPerMinute = 60
	}
	if out.Burst <= 0 {
		out.Burst = 10
	}
	return out
}

// oidcRateLimiter is a bounded keyed token-bucket pool. Entries idle longer
// than the eviction horizon are dropped so a spoofed-IP flood cannot grow the
// map without bound.
type oidcRateLimiter struct {
	mu        sync.Mutex
	buckets   map[string]*rateBucket
	limit     rate.Limit
	burst     int
	lastSweep time.Time
	now       func() time.Time
}

type rateBucket struct {
	limiter  *rate.Limiter
	lastUsed time.Time
}

const (
	rateLimitSweepInterval = 10 * time.Minute
	rateLimitIdleHorizon   = 30 * time.Minute
	rateLimitMaxBuckets    = 4096
)

func newOIDCRateLimiter(perMinute, burst int) *oidcRateLimiter {
	return &oidcRateLimiter{
		buckets: make(map[string]*rateBucket),
		limit:   rate.Limit(float64(perMinute) / 60.0),
		burst:   burst,
		now:     time.Now,
	}
}

// allow consumes one token for key. When refused it returns the wait a caller
// should advertise through Retry-After.
func (l *oidcRateLimiter) allow(key string) (bool, time.Duration) {
	now := l.now()
	l.mu.Lock()
	defer l.mu.Unlock()

	if l.lastSweep.IsZero() || now.Sub(l.lastSweep) >= rateLimitSweepInterval {
		l.sweepLocked(now)
		l.lastSweep = now
	}
	bucket, ok := l.buckets[key]
	if !ok {
		if len(l.buckets) >= rateLimitMaxBuckets {
			l.sweepLocked(now)
			if len(l.buckets) >= rateLimitMaxBuckets {
				// Fail closed under key pressure rather than grow unboundedly.
				return false, time.Minute
			}
		}
		bucket = &rateBucket{limiter: rate.NewLimiter(l.limit, l.burst)}
		l.buckets[key] = bucket
	}
	bucket.lastUsed = now
	// Reserve first so a refused call still reports the exact wait, then cancel
	// it if the token was actually available. ReserveN never fails, and Delay
	// on a successful reservation is 0.
	reservation := bucket.limiter.ReserveN(now, 1)
	if !reservation.OK() {
		return false, time.Minute
	}
	delay := reservation.DelayFrom(now)
	if delay == 0 {
		return true, 0
	}
	reservation.CancelAt(now)
	wait := delay
	if wait <= 0 {
		wait = time.Second
	}
	return false, wait.Round(time.Second)
}

func (l *oidcRateLimiter) sweepLocked(now time.Time) {
	for key, bucket := range l.buckets {
		if now.Sub(bucket.lastUsed) >= rateLimitIdleHorizon {
			delete(l.buckets, key)
		}
	}
}

// oidcRateLimiters bundles the three budgets used by the protocol surface.
type oidcRateLimiters struct {
	authorize  *oidcRateLimiter
	token      *oidcRateLimiter
	management *oidcRateLimiter
}

func newOIDCRateLimiters(cfg OIDCRateLimitConfig) *oidcRateLimiters {
	c := cfg.withDefaults()
	return &oidcRateLimiters{
		authorize:  newOIDCRateLimiter(c.AuthorizePerMinute, c.Burst),
		token:      newOIDCRateLimiter(c.TokenPerMinute, c.Burst),
		management: newOIDCRateLimiter(c.ManagementPerMinute, c.Burst),
	}
}

// rateLimitKey combines the client (when known) with the caller IP so one
// misbehaving client cannot exhaust the budget of another behind the same NAT,
// and a single IP cannot brute-force every client's secrets.
func rateLimitKey(prefix, clientID, ip string) string {
	return prefix + "|" + clientID + "|" + ip
}

// writeRateLimited answers 429 with an OAuth-readable body and Retry-After.
func writeRateLimited(w http.ResponseWriter, retryAfter time.Duration) {
	seconds := int(retryAfter.Seconds())
	if seconds < 1 {
		seconds = 1
	}
	w.Header().Set("Retry-After", strconv.Itoa(seconds))
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusTooManyRequests)
	_, _ = w.Write([]byte(`{"error":"temporarily_unavailable","error_description":"too many requests; retry later"}`))
}
