package httpapi

import (
	"testing"
	"time"
)

// TestOIDCRateLimiterBurstAndRefill pins the token-bucket behaviour the OIDC
// endpoints rely on: a burst is allowed, the next call is refused with a
// Retry-After hint, and time refills the bucket.
func TestOIDCRateLimiterBurstAndRefill(t *testing.T) {
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	limiter := newOIDCRateLimiter(6, 3) // 6/min => one token every 10s
	limiter.now = func() time.Time { return now }

	for i := 0; i < 3; i++ {
		if ok, _ := limiter.allow("a|client|1.2.3.4"); !ok {
			t.Fatalf("burst call %d refused", i)
		}
	}
	ok, wait := limiter.allow("a|client|1.2.3.4")
	if ok {
		t.Fatal("fourth call allowed beyond burst")
	}
	if wait <= 0 || wait > 10*time.Second {
		t.Errorf("retry wait = %v, want (0,10s]", wait)
	}

	now = now.Add(10 * time.Second)
	if ok, _ := limiter.allow("a|client|1.2.3.4"); !ok {
		t.Fatal("refilled token was refused")
	}

	// A different key has an independent budget.
	if ok, _ := limiter.allow("a|other|5.6.7.8"); !ok {
		t.Fatal("independent key refused")
	}
}

// TestOIDCRateLimitKeyIsolation proves client and IP both partition the budget.
func TestOIDCRateLimitKeyIsolation(t *testing.T) {
	if rateLimitKey("token", "c1", "1.1.1.1") == rateLimitKey("token", "c2", "1.1.1.1") {
		t.Error("different clients share a key")
	}
	if rateLimitKey("token", "c1", "1.1.1.1") == rateLimitKey("token", "c1", "2.2.2.2") {
		t.Error("different IPs share a key")
	}
	if rateLimitKey("token", "c1", "1.1.1.1") == rateLimitKey("authorize", "c1", "1.1.1.1") {
		t.Error("different endpoint budgets share a key")
	}
}

// TestOIDCRateLimiterSweepsIdleKeys proves the map is bounded over time.
func TestOIDCRateLimiterSweepsIdleKeys(t *testing.T) {
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	limiter := newOIDCRateLimiter(6, 3)
	limiter.now = func() time.Time { return now }
	for i := 0; i < 50; i++ {
		limiter.allow("k" + string(rune('a'+i%26)) + string(rune('0'+i%10)))
	}
	now = now.Add(2 * rateLimitIdleHorizon)
	limiter.allow("fresh")
	if len(limiter.buckets) > 2 {
		t.Errorf("buckets after sweep = %d, want only fresh entries", len(limiter.buckets))
	}
}

func TestOIDCRateLimitDefaults(t *testing.T) {
	cfg := OIDCRateLimitConfig{}.withDefaults()
	if cfg.AuthorizePerMinute <= 0 || cfg.TokenPerMinute <= 0 || cfg.ManagementPerMinute <= 0 || cfg.Burst <= 0 {
		t.Fatalf("defaults incomplete: %+v", cfg)
	}
	if cfg.TokenPerMinute <= cfg.AuthorizePerMinute {
		t.Error("token budget should exceed authorize budget")
	}
}
