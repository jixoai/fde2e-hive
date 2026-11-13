package bandwidth

import "testing"

// TestPoolArithmetic pins the product example: 20000 total, 2000 TURN, 4000
// fixed, two elastic endpoints with weights 1 and 3 -> shared 14000, shares
// 3500 / 10500.
func TestPoolArithmetic(t *testing.T) {
	pool := Pool{LimitKbps: 20000, TurnKbps: 2000, FixedKbps: 4000, ElasticWeightTotal: 4}
	if got := pool.SharedKbps(); got != 14000 {
		t.Fatalf("SharedKbps = %d, want 14000", got)
	}
	if got := pool.EffectiveKbps(ModeElastic, 0, 1); got != 3500 {
		t.Errorf("elastic weight 1 = %d, want 3500", got)
	}
	if got := pool.EffectiveKbps(ModeElastic, 0, 3); got != 10500 {
		t.Errorf("elastic weight 3 = %d, want 10500", got)
	}
	if got := pool.EffectiveKbps(ModeFixed, 4000, 1); got != 4000 {
		t.Errorf("fixed = %d, want the reservation 4000", got)
	}
}

func TestPoolOverdrawnClampsToZero(t *testing.T) {
	pool := Pool{LimitKbps: 5000, TurnKbps: 2000, FixedKbps: 4000, ElasticWeightTotal: 1}
	if got := pool.SharedKbps(); got != 0 {
		t.Fatalf("SharedKbps = %d, want 0 (fixed+TURN exceed the pool)", got)
	}
	if got := pool.EffectiveKbps(ModeElastic, 0, 7); got != 0 {
		t.Errorf("elastic share = %d, want 0", got)
	}
}

func TestPoolNoElasticEndpoints(t *testing.T) {
	pool := Pool{LimitKbps: 20000, TurnKbps: 2000, FixedKbps: 4000}
	if got := pool.EffectiveKbps(ModeElastic, 0, 1); got != 0 {
		t.Errorf("elastic share without elastic peers = %d, want 0", got)
	}
}

func TestModeAndWeightBounds(t *testing.T) {
	for _, mode := range Modes() {
		if !ValidMode(mode) {
			t.Errorf("Modes() contains invalid %q", mode)
		}
	}
	if ValidMode("shared") {
		t.Error("unknown mode accepted")
	}
	if Modes()[0] != ModeFixed {
		t.Errorf("default mode = %q, want fixed first", Modes()[0])
	}
	if DefaultWeight < MinWeight || DefaultWeight > MaxWeight {
		t.Errorf("DefaultWeight %d outside [%d,%d]", DefaultWeight, MinWeight, MaxWeight)
	}
}
