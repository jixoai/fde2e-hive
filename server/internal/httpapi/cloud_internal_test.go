package httpapi

import "testing"

// moduleCapabilitySatisfied ordering for the cloud module: cloud:operate
// implies cloud:read (granting operate lets the console list what it can act
// on), while cloud:read alone never satisfies cloud:operate.
func TestCloudModuleCapabilityOrdering(t *testing.T) {
	cases := []struct {
		held     map[string]bool
		required string
		want     bool
	}{
		{map[string]bool{}, capCloudRead, false},
		{map[string]bool{}, capCloudOperate, false},
		{map[string]bool{capCloudRead: true}, capCloudRead, true},
		{map[string]bool{capCloudRead: true}, capCloudOperate, false},
		{map[string]bool{capCloudOperate: true}, capCloudOperate, true},
		{map[string]bool{capCloudOperate: true}, capCloudRead, true},
	}
	for _, tc := range cases {
		if got := moduleCapabilitySatisfied(tc.held, tc.required); got != tc.want {
			t.Errorf("moduleCapabilitySatisfied(%v, %q) = %v, want %v", tc.held, tc.required, got, tc.want)
		}
	}
}
