package httpapi

import (
	"testing"

	"github.com/jixoai/fde2e-hive/server/internal/testfixture"
)

// TestTestFixtureScopeRulesParity pins the testfixture package's duplicated
// scope rules against httpapi's single source: tokenScopeOrder,
// scopeRequiredCapability and moduleCapabilitySatisfied must agree for every
// scope and capability the harness can emit. If httpapi changes a rule and the
// fixture copy is not updated, this fails loudly.
func TestTestFixtureScopeRulesParity(t *testing.T) {
	if len(testfixture.TokenScopeOrder) != len(tokenScopeOrder) {
		t.Fatalf("scope whitelist length drift: testfixture=%d httpapi=%d", len(testfixture.TokenScopeOrder), len(tokenScopeOrder))
	}
	for i, scope := range tokenScopeOrder {
		if testfixture.TokenScopeOrder[i] != scope {
			t.Errorf("scope[%d]: testfixture=%q httpapi=%q", i, testfixture.TokenScopeOrder[i], scope)
		}
		if got, want := testfixture.ScopeRequiredCapability(scope), scopeRequiredCapability(scope); got != want {
			t.Errorf("scopeRequiredCapability(%q): testfixture=%q httpapi=%q", scope, got, want)
		}
	}

	// moduleCapabilitySatisfied: exhaustively compare over every capability
	// slug the module rules mention and every combination of held grants.
	requiredCapabilities := []string{
		"tunnels:read", "tunnels:write", "tunnels:release",
		"webrtc:read", "webrtc:issue",
		"dive:read", "dive:write",
		"models:read", "models:write",
		"tokenapi:read", "tokenapi:write", "tokenapi:reveal",
		"domains:read", "domains:write", "domains:release",
		"cloud:read", "cloud:operate",
		"mail.basic", "chat.basic",
	}
	// Test single-holder and a few multi-holder sets (covers every write/read
	// implication pair without a 2^17 sweep).
	heldSets := []map[string]bool{
		{},
		{"tunnels:write": true},
		{"tunnels:release": true},
		{"webrtc:issue": true},
		{"dive:write": true},
		{"models:write": true},
		{"tokenapi:write": true},
		{"tokenapi:reveal": true},
		{"tokenapi:write": true, "tokenapi:reveal": true},
		{"domains:write": true},
		{"domains:release": true},
		{"cloud:operate": true},
		{"mail.basic": true},
		{"chat.basic": true},
	}
	for _, held := range heldSets {
		for _, required := range requiredCapabilities {
			if got, want := testfixture.ModuleCapabilitySatisfied(held, required), moduleCapabilitySatisfied(held, required); got != want {
				t.Errorf("moduleCapabilitySatisfied(%v, %q): testfixture=%v httpapi=%v", held, required, got, want)
			}
		}
	}
}
