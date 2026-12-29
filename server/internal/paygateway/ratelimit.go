package paygateway

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"sync"
	"time"
)

// tokenBucketLimiter is a bounded per-key token bucket (in-process). An empty
// key or a full bucket allows the request; each key holds at most one token
// burst. Stale entries are pruned opportunistically so an attacker cannot grow
// the map without bound.
type tokenBucketLimiter struct {
	mu      sync.Mutex
	rate    float64 // tokens per second
	burst   float64 // bucket capacity
	buckets map[string]*tokenBucket
	lastGC  time.Time
}

type tokenBucket struct {
	tokens float64
	last   time.Time
}

func newTokenBucketLimiter(rate float64, burst int) *tokenBucketLimiter {
	if rate <= 0 {
		rate = 1
	}
	if burst <= 0 {
		burst = 1
	}
	return &tokenBucketLimiter{
		rate:    rate,
		burst:   float64(burst),
		buckets: make(map[string]*tokenBucket),
	}
}

func (l *tokenBucketLimiter) allow(key string, now time.Time) (bool, time.Duration) {
	if key == "" {
		return true, 0
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.lastGC.IsZero() || now.Sub(l.lastGC) > time.Minute {
		l.gcLocked(now)
	}
	b, ok := l.buckets[key]
	if !ok {
		b = &tokenBucket{tokens: l.burst, last: now}
		l.buckets[key] = b
	}
	elapsed := now.Sub(b.last).Seconds()
	if elapsed > 0 {
		b.tokens += elapsed * l.rate
		if b.tokens > l.burst {
			b.tokens = l.burst
		}
	}
	b.last = now
	if b.tokens >= 1 {
		b.tokens--
		return true, 0
	}
	waitSeconds := (1 - b.tokens) / l.rate
	retry := time.Duration(waitSeconds * float64(time.Second))
	if retry < time.Second {
		retry = time.Second
	}
	return false, retry
}

const maxLimiterBuckets = 4096
const limiterIdleTTL = 10 * time.Minute

func (l *tokenBucketLimiter) gcLocked(now time.Time) {
	l.lastGC = now
	if len(l.buckets) <= maxLimiterBuckets {
		// Still remove entries idle long enough once the map is large.
		if len(l.buckets) < maxLimiterBuckets/2 {
			return
		}
	}
	for key, b := range l.buckets {
		if now.Sub(b.last) > limiterIdleTTL {
			delete(l.buckets, key)
		}
	}
	if len(l.buckets) > maxLimiterBuckets {
		// Hard cap: drop arbitrary entries beyond the cap (oldest unknown; any
		// eviction only relaxes throttling for one client).
		n := 0
		for key := range l.buckets {
			if n >= maxLimiterBuckets {
				break
			}
			delete(l.buckets, key)
			n++
		}
	}
}

func newRequestID() string {
	var buf [12]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return fmt.Sprintf("r-%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(buf[:])
}

// retryAfterSeconds rounds a retry duration up to whole seconds (>=1).
func retryAfterSeconds(d time.Duration) int {
	secs := int((d + time.Second - 1) / time.Second)
	if secs < 1 {
		secs = 1
	}
	return secs
}
