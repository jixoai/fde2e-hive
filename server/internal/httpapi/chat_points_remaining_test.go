package httpapi

import (
	"encoding/json"
	"testing"
)

// TestMagpieUsageFromMe pins the /v1/magpie/me limits parser used by
// POST /api/chat/points/refresh: total-period limit preferred, first limit as
// fallback, USD -> cents rounding, and ok=false when no positive cost limit
// exists (the cache is then kept untouched). The wallet balance is never
// derived from the Magpie body.
func TestMagpieUsageFromMe(t *testing.T) {
	parse := func(raw string) (int, bool) {
		t.Helper()
		var body map[string]json.RawMessage
		if err := json.Unmarshal([]byte(raw), &body); err != nil {
			t.Fatalf("unmarshal %s: %v", raw, err)
		}
		return magpieUsageFromMe(body)
	}

	// period=total is preferred even when it is not the first limit.
	used, ok := parse(`{"limits":[` +
		`{"period":"day","cost":1.00,"costLeft":2.00,"costLimit":3.00},` +
		`{"period":"total","cost":0.40,"costLeft":9.60,"costLimit":10.00}]}`)
	if !ok || used != 40 {
		t.Errorf("total limit parse = used %d ok %v, want 40/true", used, ok)
	}

	// Rounding to nearest cent (0.3335 USD -> 33 cents).
	used, ok = parse(`{"limits":[{"period":"total","cost":0.3335,"costLeft":9.6665,"costLimit":10}]}`)
	if !ok || used != 33 {
		t.Errorf("rounding parse = used %d ok %v, want 33/true", used, ok)
	}

	// No period=total: the first limit is used.
	used, ok = parse(`{"limits":[{"period":"month","cost":1.23,"costLeft":3.77,"costLimit":5}]}`)
	if !ok || used != 123 {
		t.Errorf("first-limit fallback = used %d ok %v, want 123/true", used, ok)
	}

	// Fully spent total limit: used is the full cost.
	used, ok = parse(`{"limits":[{"period":"total","cost":10,"costLeft":0,"costLimit":10}]}`)
	if !ok || used != 1000 {
		t.Errorf("spent limit parse = used %d ok %v, want 1000/true", used, ok)
	}

	// Limit with no cost cap: no usable total limit -> keep cache (ok=false).
	if used, ok = parse(`{"limits":[{"period":"total","cost":0.05}]}`); ok {
		t.Errorf("no-cap parse = used %d ok %v, want ok=false", used, ok)
	}
	if used, ok = parse(`{"limits":[{"period":"day","cost":0.25}]}`); ok {
		t.Errorf("day-only no-cap parse = used %d ok %v, want ok=false", used, ok)
	}

	// Negative values clamp to 0 (only after a limit exists).
	used, ok = parse(`{"limits":[{"period":"total","cost":-1,"costLeft":-2,"costLimit":10}]}`)
	if !ok || used != 0 {
		t.Errorf("negative clamp = used %d ok %v, want 0/true", used, ok)
	}

	// Missing/empty limits: no usable limit, cache must be preserved.
	if used, ok = parse(`{}`); ok {
		t.Errorf("missing limits = used %d ok %v, want ok=false", used, ok)
	}
	if used, ok = parse(`{"limits":[]}`); ok {
		t.Errorf("empty limits = used %d ok %v, want ok=false", used, ok)
	}
	if used, ok = parse(`{"limits":null}`); ok {
		t.Errorf("null limits = used %d ok %v, want ok=false", used, ok)
	}
	if used, ok = parse(`{"limits":"bogus"}`); ok {
		t.Errorf("bad limits type = used %d ok %v, want ok=false", used, ok)
	}
}
