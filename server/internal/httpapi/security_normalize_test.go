package httpapi

import "testing"

// TestSecurityNormalizeInviteCode pins the create/redeem normalization contract
// shared with slice A (auth_flows.go authFlowNormalizeInviteCode): trim → upper
// → [\s_] → '-' → collapse '-' → trim '-'. Drift here means invite redemption
// never matches, so the rules are asserted explicitly.
func TestSecurityNormalizeInviteCode(t *testing.T) {
	cases := []struct {
		raw  string
		want string
	}{
		{"  abcd-efgh  ", "ABCD-EFGH"},
		{"abcd_efgh", "ABCD-EFGH"},
		{"ab  cd", "AB-CD"},
		{"  --ab--cd--  ", "AB-CD"},
		{"ab\tcd", "AB-CD"},
		{"ab\ncd", "AB-CD"},
		{"A_bC", "A-BC"},
	}
	for _, tc := range cases {
		got, ok := normalizeInviteCode(tc.raw)
		if !ok || got != tc.want {
			t.Errorf("normalizeInviteCode(%q) = %q,%v, want %q,true", tc.raw, got, ok, tc.want)
		}
	}
	for _, bad := range []string{"", "   ", "---", "AB\x00CD"} {
		if got, ok := normalizeInviteCode(bad); ok {
			t.Errorf("normalizeInviteCode(%q) = %q, want rejected", bad, got)
		}
	}
	// Generated codes are canonical: normalization is the identity transform,
	// so the stored hash and the redeem-side hash agree by construction.
	for i := 0; i < 16; i++ {
		code, err := newInviteCode()
		if err != nil {
			t.Fatalf("newInviteCode: %v", err)
		}
		normalized, ok := normalizeInviteCode(code)
		if !ok || normalized != code {
			t.Fatalf("generated code %q normalized to %q,%v", code, normalized, ok)
		}
	}
}
