package testfixture_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/jixoai/fde2e-hive/server/internal/testfixture"
)

// TestExampleScenariosParse pins every committed QA example scenario against
// the strict parser so the docs cannot drift from the accepted schema.
func TestExampleScenariosParse(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("..", "..", "..", "qa", "test-fixtures", "scenarios", "*.json"))
	if err != nil {
		t.Fatalf("glob scenarios: %v", err)
	}
	if len(files) == 0 {
		t.Fatal("no example scenarios found")
	}
	for _, file := range files {
		raw, readErr := os.ReadFile(file)
		if readErr != nil {
			t.Fatalf("read %s: %v", file, readErr)
		}
		scene, apiErr := testfixture.ParseScenario(raw)
		if apiErr != nil {
			t.Errorf("%s rejected: %s (%s)", file, apiErr.Message, apiErr.Hint)
			continue
		}
		if scene.Name == "" || len(scene.Accounts) == 0 || len(scene.Steps) == 0 {
			t.Errorf("%s parsed incomplete: %+v", file, scene)
		}
	}
}
