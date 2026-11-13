// Package bandwidth is the single Go source for the account bandwidth pool
// model: a fixed reservation per account, split by access points that either
// reserve (mode=fixed) or share the remainder by weight (mode=elastic).
//
//	pool   = accounts.bandwidth_kbps
//	shared = max(0, pool - accounts.turn_bandwidth_kbps - Σ fixed reservations)
//	share  = shared × weight / Σ(active elastic weights)      (elastic only)
//
// The SQL queries under internal/db/queries mirror this arithmetic exactly
// (same predicate: status='active' AND not expired), and the endpoint tests
// assert SQL and Go agree — keep the two in lockstep.
package bandwidth

// Allocation modes.
const (
	// ModeFixed reserves bandwidth_kbps from the account pool. The reservation
	// is deducted even while the endpoint is idle; elastic endpoints can never
	// borrow it.
	ModeFixed = "fixed"
	// ModeElastic reserves nothing and receives a share of the remaining pool,
	// proportional to its weight.
	ModeElastic = "elastic"
)

// Weight bounds (elastic only; fixed endpoints always carry DefaultWeight).
const (
	DefaultWeight = 1
	MinWeight     = 1
	MaxWeight     = 100
)

// Modes lists the allocation modes in product order (fixed first: it is the
// default and the only mode that consumes quota).
func Modes() []string { return []string{ModeFixed, ModeElastic} }

// ValidMode reports whether mode is a supported allocation mode.
func ValidMode(mode string) bool { return mode == ModeFixed || mode == ModeElastic }

// Pool is the account-level allocation state over effective-active endpoints.
// All values are kbps.
type Pool struct {
	LimitKbps int64
	TurnKbps  int64
	// FixedKbps is Σ bandwidth_kbps of effective-active fixed endpoints.
	FixedKbps int64
	// ElasticWeightTotal is Σ bandwidth_weight of effective-active elastic
	// endpoints (0 when the account has none).
	ElasticWeightTotal int64
}

// SharedKbps is the bandwidth left for elastic endpoints: the account pool
// minus the TURN reservation and every fixed reservation, never negative.
func (p Pool) SharedKbps() int64 {
	shared := p.LimitKbps - p.TurnKbps - p.FixedKbps
	if shared < 0 {
		return 0
	}
	return shared
}

// EffectiveKbps returns the bandwidth cap an endpoint may use right now.
// Fixed endpoints get their exact reservation; elastic endpoints get
// shared × weight / Σ weights, truncated toward zero exactly like the SQL
// integer division.
func (p Pool) EffectiveKbps(mode string, fixedKbps, weight int) int {
	if mode != ModeElastic {
		return fixedKbps
	}
	if weight < MinWeight || p.ElasticWeightTotal <= 0 {
		return 0
	}
	return int(p.SharedKbps() * int64(weight) / p.ElasticWeightTotal)
}
