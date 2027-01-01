package httpapi

import (
	"encoding/json"
	"testing"
)

// TestMagpieUsageFromMe pins the /v1/magpie/me limits parser used by
// POST /api/chat/points/refresh: total-period limit preferred, first limit as
// fallback, USD -> cents rounding, and remaining being nil when no cap exists.
func TestMagpieUsageFromMe(t *testing.T) {
	parse := func(raw string) (int, *int, bool) {
		t.Helper()
		var body map[string]json.RawMessage
		if err := json.Unmarshal([]byte(raw), &body); err != nil {
			t.Fatalf("unmarshal %s: %v", raw, err)
		}
		return magpieUsageFromMe(body)
	}

	// period=total is preferred even when it is not the first limit.
	used, remaining, ok := parse(`{"limits":[` +
		`{"period":"day","cost":1.00,"costLeft":2.00,"costLimit":3.00},` +
		`{"period":"total","cost":0.40,"costLeft":9.60,"costLimit":10.00}]}`)
	if !ok || used != 40 || remaining == nil || *remaining != 960 {
		t.Errorf("total limit parse = used %d remaining %v ok %v, want 40/960/true", used, remaining, ok)
	}

	// Rounding to nearest cent (0.3335 USD -> 33 cents, 9.6665 -> 967).
	used, remaining, ok = parse(`{"limits":[{"period":"total","cost":0.3335,"costLeft":9.6665,"costLimit":10}]}`)
	if !ok || used != 33 || remaining == nil || *remaining != 967 {
		t.Errorf("rounding parse = used %d remaining %v ok %v, want 33/967/true", used, remaining, ok)
	}

	// No period=total: the first limit is used.
	used, remaining, ok = parse(`{"limits":[{"period":"month","cost":1.23,"costLeft":3.77,"costLimit":5}]}`)
	if !ok || used != 123 || remaining == nil || *remaining != 377 {
		t.Errorf("first-limit fallback = used %d remaining %v ok %v, want 123/377/true", used, remaining, ok)
	}

	// Fully spent total limit: remaining is 0, not nil.
	used, remaining, ok = parse(`{"limits":[{"period":"total","cost":10,"costLeft":0,"costLimit":10}]}`)
	if !ok || used != 1000 || remaining == nil || *remaining != 0 {
		t.Errorf("spent limit parse = used %d remaining %v ok %v, want 1000/0/true", used, remaining, ok)
	}

	// Limit with no cost cap: no usable total limit -> keep cache (ok=false).
	// Without a total limit remaining stays unknown (nil).
	if used, remaining, ok = parse(`{"limits":[{"period":"total","cost":0.05}]}`); ok || remaining != nil {
		t.Errorf("no-cap parse = used %d remaining %v ok %v, want ok=false", used, remaining, ok)
	}
	if used, remaining, ok = parse(`{"limits":[{"period":"day","cost":0.25}]}`); ok || remaining != nil {
		t.Errorf("day-only no-cap parse = used %d remaining %v ok %v, want ok=false", used, remaining, ok)
	}

	// Negative values clamp to 0 (only after a limit exists).
	used, remaining, ok = parse(`{"limits":[{"period":"total","cost":-1,"costLeft":-2,"costLimit":10}]}`)
	if !ok || used != 0 || remaining == nil || *remaining != 0 {
		t.Errorf("negative clamp = used %d remaining %v ok %v, want 0/0/true", used, remaining, ok)
	}

	// Missing/empty limits: no usable limit, cache must be preserved.
	if used, remaining, ok = parse(`{}`); ok || remaining != nil {
		t.Errorf("missing limits = used %d remaining %v ok %v, want ok=false", used, remaining, ok)
	}
	if used, remaining, ok = parse(`{"limits":[]}`); ok || remaining != nil {
		t.Errorf("empty limits = used %d remaining %v ok %v, want ok=false", used, remaining, ok)
	}
	if used, remaining, ok = parse(`{"limits":null}`); ok || remaining != nil {
		t.Errorf("null limits = used %d remaining %v ok %v, want ok=false", used, remaining, ok)
	}
	if used, remaining, ok = parse(`{"limits":"bogus"}`); ok || remaining != nil {
		t.Errorf("bad limits type = used %d remaining %v ok %v, want ok=false", used, remaining, ok)
	}
}
