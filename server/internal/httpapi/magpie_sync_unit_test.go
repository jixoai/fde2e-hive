package httpapi

import (
	"testing"
	"time"

	"github.com/jixoai/fde2e-hive/server/internal/magpie"
)

// TestMagpieUsageCacheHelpers pins the cents conversion and used-cache rules:
// negative USD values clamp to 0, used.cost is preferred over spend.total.cost
// and the wallet balance is never derived from Magpie responses.
func TestMagpieUsageCacheHelpers(t *testing.T) {
	if got := magpieRoundCents(-0.5); got != 0 {
		t.Errorf("magpieRoundCents(-0.5) = %d, want 0", got)
	}
	if got := magpieRoundCents(1.239); got != 124 {
		t.Errorf("magpieRoundCents(1.239) = %d, want 124", got)
	}

	// used.cost present: used = cost, fresh=true.
	withUsed := magpie.AdminKey{Used: &magpie.AdminStatus{Cost: 1.23, CostLimit: 5, CostLeft: 3.77}}
	used, fresh, ok := magpieUsedCacheFromKey(withUsed, true, 0)
	if !ok || !fresh || used != 123 {
		t.Errorf("used cache = used:%d fresh:%v ok:%v, want 123/true/true", used, fresh, ok)
	}

	// used absent: spend.total.cost fallback, fresh=false (usage_synced_at not bumped).
	spendOnly := magpie.AdminKey{Spend: &magpie.AdminSpend{Total: magpie.AdminSpendWindow{Cost: 0.5}}}
	used, fresh, ok = magpieUsedCacheFromKey(spendOnly, true, 0)
	if !ok || fresh || used != 50 {
		t.Errorf("spend cache = used:%d fresh:%v ok:%v, want 50/false/true", used, fresh, ok)
	}

	// Neither used nor spend: keep previous used, fresh=false.
	empty := magpie.AdminKey{}
	used, fresh, ok = magpieUsedCacheFromKey(empty, true, 123)
	if !ok || fresh || used != 123 {
		t.Errorf("empty cache = used:%d fresh:%v ok:%v, want 123/false/true", used, fresh, ok)
	}

	// Key omitted from response: no cache write.
	if _, _, ok := magpieUsedCacheFromKey(magpie.AdminKey{}, false, 0); ok {
		t.Error("missing key must not produce a cache update")
	}

	// Internal derived Magpie limit = balance + used (clamped >= 0).
	if got := magpieLimitCents(967, 33); got != 1000 {
		t.Errorf("magpieLimitCents(967, 33) = %d, want 1000", got)
	}
	if got := magpieLimitCents(0, 33); got != 33 {
		t.Errorf("magpieLimitCents(0, 33) = %d, want 33", got)
	}
	if got := magpieLimitCents(-5, -7); got != 0 {
		t.Errorf("magpieLimitCents(-5, -7) = %d, want 0", got)
	}
}

// TestMagpieSyncIntervalAccessor pins the exported interval/timeout contract
// shared by main.go: a zero/negative configured value falls back to 5m, a
// positive value is used as-is, and one serve round is bounded to 60s.
func TestMagpieSyncIntervalAccessor(t *testing.T) {
	if got := MagpieSyncInterval(0); got != 5*time.Minute {
		t.Errorf("MagpieSyncInterval(0) = %s, want 5m", got)
	}
	if got := MagpieSyncInterval(-1); got != 5*time.Minute {
		t.Errorf("MagpieSyncInterval(-1) = %s, want 5m", got)
	}
	if got := MagpieSyncInterval(45 * time.Second); got != 45*time.Second {
		t.Errorf("MagpieSyncInterval(45s) = %s, want 45s", got)
	}
	if MagpieSyncRunTimeout != 60*time.Second {
		t.Errorf("MagpieSyncRunTimeout = %s, want 60s", MagpieSyncRunTimeout)
	}
}
