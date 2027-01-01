package httpapi

import (
	"encoding/json"
	"testing"
)

// TestMagpieUsageFromMe pins the /v1/magpie/me limits parser used by
// POST /api/chat/points/refresh: total-period limit preferred, first limit as
// fallback, USD -> cents rounding for BOTH used (cost) and balance (costLeft),
// and ok=false when no positive cost limit exists (the cache is then kept
// untouched).
func TestMagpieUsageFromMe(t *testing.T) {
	parse := func(raw string) (magpieUsageRound, bool) {
		t.Helper()
		var body map[string]json.RawMessage
		if err := json.Unmarshal([]byte(raw), &body); err != nil {
			t.Fatalf("unmarshal %s: %v", raw, err)
		}
		return magpieUsageFromMe(body)
	}

	// period=total is preferred even when it is not the first limit.
	usage, ok := parse(`{"limits":[` +
		`{"period":"day","cost":1.00,"costLeft":2.00,"costLimit":3.00},` +
		`{"period":"total","cost":0.40,"costLeft":9.60,"costLimit":10.00}]}`)
	if !ok || usage.usedCents != 40 || usage.balanceCents != 960 {
		t.Errorf("total limit parse = %+v ok %v, want used 40 balance 960 ok true", usage, ok)
	}

	// Rounding to nearest cent (0.3335 USD -> 33 cents used, 9.6665 -> 967 balance).
	usage, ok = parse(`{"limits":[{"period":"total","cost":0.3335,"costLeft":9.6665,"costLimit":10}]}`)
	if !ok || usage.usedCents != 33 || usage.balanceCents != 967 {
		t.Errorf("rounding parse = %+v ok %v, want used 33 balance 967", usage, ok)
	}

	// No period=total: the first limit is used.
	usage, ok = parse(`{"limits":[{"period":"month","cost":1.23,"costLeft":3.77,"costLimit":5}]}`)
	if !ok || usage.usedCents != 123 || usage.balanceCents != 377 {
		t.Errorf("first-limit fallback = %+v ok %v, want used 123 balance 377", usage, ok)
	}

	// Fully spent total limit: used is the full cost and balance is 0.
	usage, ok = parse(`{"limits":[{"period":"total","cost":10,"costLeft":0,"costLimit":10}]}`)
	if !ok || usage.usedCents != 1000 || usage.balanceCents != 0 {
		t.Errorf("spent limit parse = %+v ok %v, want used 1000 balance 0", usage, ok)
	}

	// costLeft omitted: derive balance from costLimit - cost.
	usage, ok = parse(`{"limits":[{"period":"total","cost":1.00,"costLimit":10}]}`)
	if !ok || usage.usedCents != 100 || usage.balanceCents != 900 {
		t.Errorf("omitted costLeft parse = %+v ok %v, want used 100 balance 900", usage, ok)
	}

	// Limit with no positive cost limit: no usable total limit -> keep cache (ok=false).
	if usage, ok = parse(`{"limits":[{"period":"total","cost":0.05,"costLeft":0.05}]}`); ok {
		t.Errorf("no-limit parse = %+v ok %v, want ok=false", usage, ok)
	}
	if usage, ok = parse(`{"limits":[{"period":"day","cost":0.25}]}`); ok {
		t.Errorf("day-only no-limit parse = %+v ok %v, want ok=false", usage, ok)
	}

	// Negative values clamp to 0 (only after a limit exists).
	usage, ok = parse(`{"limits":[{"period":"total","cost":-1,"costLeft":-2,"costLimit":10}]}`)
	if !ok || usage.usedCents != 0 || usage.balanceCents != 0 {
		t.Errorf("negative clamp = %+v ok %v, want 0/0/true", usage, ok)
	}

	// Missing/empty limits: no usable limit, cache must be preserved.
	if usage, ok = parse(`{}`); ok {
		t.Errorf("missing limits = %+v ok %v, want ok=false", usage, ok)
	}
	if usage, ok = parse(`{"limits":[]}`); ok {
		t.Errorf("empty limits = %+v ok %v, want ok=false", usage, ok)
	}
	if usage, ok = parse(`{"limits":null}`); ok {
		t.Errorf("null limits = %+v ok %v, want ok=false", usage, ok)
	}
	if usage, ok = parse(`{"limits":"bogus"}`); ok {
		t.Errorf("bad limits type = %+v ok %v, want ok=false", usage, ok)
	}
}
