package httpapi

import (
	"testing"
	"time"

	"github.com/jixoai/fde2e-hive/server/internal/magpie"
)

// TestMagpieUsageCacheHelpers pins the cents conversion and fallback rules:
// negative USD values clamp to 0, used.costLeft becomes remaining only when a
// cost limit exists, and a response omitting `used` derives remaining from the
// new cap without claiming freshness.
func TestMagpieUsageCacheHelpers(t *testing.T) {
	if got := magpieRoundCents(-0.5); got != 0 {
		t.Errorf("magpieRoundCents(-0.5) = %d, want 0", got)
	}
	if got := magpieRoundCents(1.239); got != 124 {
		t.Errorf("magpieRoundCents(1.239) = %d, want 124", got)
	}

	// used.cost present with a limit: remaining = costLeft.
	limited := magpie.AdminKey{Used: &magpie.AdminStatus{Cost: 1.23, CostLimit: 5, CostLeft: 3.77}}
	used, remaining, fresh, ok := magpieUsageCacheFromKey(limited, true, 500, 0)
	if !ok || !fresh || used != 123 || remaining == nil || *remaining != 377 {
		t.Errorf("limited key cache = used:%d remaining:%v fresh:%v ok:%v", used, remaining, fresh, ok)
	}

	// used.cost present without a limit (negative costLeft clamps).
	unlimited := magpie.AdminKey{Used: &magpie.AdminStatus{Cost: 2, CostLimit: 0, CostLeft: -1}}
	used, remaining, fresh, ok = magpieUsageCacheFromKey(unlimited, true, 500, 0)
	if !ok || !fresh || used != 200 || remaining != nil {
		t.Errorf("unlimited used cache = used:%d remaining:%v fresh:%v ok:%v", used, remaining, fresh, ok)
	}

	// used absent: spend.total.cost fallback, remaining = newCap - used (clamped).
	spendOnly := magpie.AdminKey{Spend: &magpie.AdminSpend{Total: magpie.AdminSpendWindow{Cost: 0.5}}}
	used, remaining, fresh, ok = magpieUsageCacheFromKey(spendOnly, true, 100, 0)
	if !ok || fresh || used != 50 || remaining == nil || *remaining != 50 {
		t.Errorf("spend cache = used:%d remaining:%v fresh:%v ok:%v", used, remaining, fresh, ok)
	}
	spendOverCap := magpie.AdminKey{Spend: &magpie.AdminSpend{Total: magpie.AdminSpendWindow{Cost: 2}}}
	_, remaining, fresh, _ = magpieUsageCacheFromKey(spendOverCap, true, 100, 0)
	if fresh || remaining == nil || *remaining != 0 {
		t.Errorf("over-cap derived remaining = %v fresh:%v, want 0/false", remaining, fresh)
	}
	// Neither used nor spend: keep previous used, derive remaining from new cap.
	empty := magpie.AdminKey{}
	used, remaining, fresh, ok = magpieUsageCacheFromKey(empty, true, 1000, 123)
	if !ok || fresh || used != 123 || remaining == nil || *remaining != 877 {
		t.Errorf("empty cache = used:%d remaining:%v fresh:%v ok:%v, want 123/877/false/true", used, remaining, fresh, ok)
	}
	// Key omitted from response: no cache write.
	if _, _, _, ok := magpieUsageCacheFromKey(magpie.AdminKey{}, false, 500, 0); ok {
		t.Error("missing key must not produce a cache update")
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
