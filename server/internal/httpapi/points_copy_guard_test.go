package httpapi

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestNoCapWordingOnPointsSurfaces pins the Owner decision that public and
// admin surfaces must not expose Magpie's private "cap" concept: the points
// admin pages and the CLI help must not say 余额上限 / 积分上限 / cost 上限 /
// total cost 上限, and must not carry the dropped remainingCents field.
func TestNoCapWordingOnPointsSurfaces(t *testing.T) {
	repoRoot := filepath.Join("..", "..", "..")
	files := []string{
		filepath.Join(repoRoot, "apps", "web", "src", "routes", "apps", "magpie-manage-page.tsx"),
		filepath.Join(repoRoot, "apps", "web", "src", "routes", "apps", "points-manage-page.tsx"),
		filepath.Join(repoRoot, "cli", "internal", "cmd", "magpie.go"),
	}
	banned := []string{"余额上限", "积分上限", "cost 上限", "total cost 上限", "remainingCents"}
	for _, path := range files {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		text := string(raw)
		for _, phrase := range banned {
			if strings.Contains(text, phrase) {
				t.Errorf("%s must not contain %q (Magpie cap wording is internal-only)", path, phrase)
			}
		}
	}
}

// TestNoCapWordingInOpenAPI guards the emitted OpenAPI descriptions/titles so a
// future handler comment cannot reintroduce "cap" wording into the CLI/API
// contract.
func TestNoCapWordingInOpenAPI(t *testing.T) {
	path := filepath.Join("..", "..", "api", "openapi.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	text := string(raw)
	for _, phrase := range []string{"余额上限", "积分上限", "cost 上限", "total cost 上限", "remainingCents"} {
		if strings.Contains(text, phrase) {
			t.Errorf("server/api/openapi.json must not contain %q", phrase)
		}
	}
}
