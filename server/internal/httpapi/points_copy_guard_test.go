package httpapi

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// capWordingBanned are the phrases that must never reach a user/admin/CLI/
// contract/OpenAPI surface: Magpie's private "cap" concept and the internal
// 100000000 ledger guard wording.
var capWordingBanned = []string{
	"余额上限",
	"积分上限",
	"cost 上限",
	"total cost 上限",
	"单账号上限",
	"额度",
	"E_POINTS_CAP_EXCEEDED",
	"balance_limit_exceeded",
	"Magpie 限额",
}

// testNoBannedPhrases fails when text contains any banned phrase.
func testNoBannedPhrases(t *testing.T, label, text string, banned []string) {
	t.Helper()
	for _, phrase := range banned {
		if strings.Contains(text, phrase) {
			t.Errorf("%s must not contain %q (cap wording is internal-only)", label, phrase)
		}
	}
}

// TestNoCapWordingOnPointsSurfaces pins the Owner decision that public and
// admin surfaces must not expose Magpie's private "cap" concept: the points
// admin pages and the CLI help must not say 余额上限 / 积分上限 / cost 上限 /
// total cost 上限 / 单账号上限 / 额度, must not carry the dropped
// remainingCents field, and must not leak the old E_POINTS_CAP_EXCEEDED code.
func TestNoCapWordingOnPointsSurfaces(t *testing.T) {
	repoRoot := filepath.Join("..", "..", "..")
	files := []string{
		filepath.Join(repoRoot, "apps", "web", "src", "routes", "apps", "magpie-manage-page.tsx"),
		filepath.Join(repoRoot, "apps", "web", "src", "routes", "apps", "points-manage-page.tsx"),
		filepath.Join(repoRoot, "cli", "internal", "cmd", "magpie.go"),
		filepath.Join(repoRoot, "server", "docs", "contract.md"),
	}
	banned := append([]string{"remainingCents"}, capWordingBanned...)
	for _, path := range files {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		testNoBannedPhrases(t, path, string(raw), banned)
	}
}

// quotedLiteral matches one double-quoted Go string literal.
var quotedLiteral = regexp.MustCompile(`"([^"\\]|\\.)*"`)

// backtickLiteral matches one raw Go string literal (struct tags included).
var backtickLiteral = regexp.MustCompile("`[^`]*`")

// TestNoCapWordingInGoSurfaceStrings scans the outward-facing string literals
// of the points/Magpie handlers (error messages, DTO doc tags, operation
// Description/Summary) while ignoring Go comments, so internal implementation
// comments may still mention Magpie limits.
func TestNoCapWordingInGoSurfaceStrings(t *testing.T) {
	files := []string{
		"chat_points.go",
		"chat_recharge.go",
		"apps_magpie.go",
		"chat_auth.go",
		"magpie_sync.go",
		"tokenapi_magpie.go",
	}
	for _, name := range files {
		raw, err := os.ReadFile(name)
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		text := string(raw)
		for _, literal := range quotedLiteral.FindAllString(text, -1) {
			testNoBannedPhrases(t, name+" literal "+literal, literal, capWordingBanned)
		}
		// Struct tags (`doc:"..."`) feed OpenAPI descriptions directly; a cap
		// phrase there must be caught too even though it is backtick-quoted.
		for _, tag := range backtickLiteral.FindAllString(text, -1) {
			testNoBannedPhrases(t, name+" tag "+tag, tag, capWordingBanned)
		}
	}
}

// TestNoCapWordingInOpenAPI guards the emitted OpenAPI descriptions/titles so a
// future handler comment cannot reintroduce "cap" wording into the CLI/API
// contract. Generic bandwidth 额度 wording is unrelated, so only Magpie/points
// specific phrases are banned here.
func TestNoCapWordingInOpenAPI(t *testing.T) {
	path := filepath.Join("..", "..", "api", "openapi.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	banned := []string{
		"余额上限",
		"积分上限",
		"cost 上限",
		"total cost 上限",
		"单账号上限",
		"余额额度",
		"分发额度",
		"可看额度",
		"默认余额额度",
		"remainingCents",
		"E_POINTS_CAP_EXCEEDED",
		"balance_limit_exceeded",
		"Magpie 限额",
		"模型/额度",
		"额度与用量",
	}
	testNoBannedPhrases(t, path, string(raw), banned)
}
