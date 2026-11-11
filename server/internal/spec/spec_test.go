package spec_test

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/jixoai/fde2e-hive/server/internal/spec"
)

func TestRenderIsDeterministic(t *testing.T) {
	first, err := spec.Render()
	if err != nil {
		t.Fatalf("first Render: %v", err)
	}
	second, err := spec.Render()
	if err != nil {
		t.Fatalf("second Render: %v", err)
	}
	if !bytes.Equal(first, second) {
		t.Fatal("Render is not deterministic: two calls produced different bytes")
	}
	if len(first) == 0 || first[len(first)-1] != '\n' {
		t.Fatal("rendered document must end with a newline")
	}
}

func TestEmitCheckRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "openapi.json")

	n, err := spec.Emit(path)
	if err != nil {
		t.Fatalf("Emit: %v", err)
	}
	if n == 0 {
		t.Fatal("Emit wrote 0 bytes")
	}
	if err := spec.Check(path); err != nil {
		t.Fatalf("Check after Emit = %v, want nil", err)
	}

	// Extending the file (like a hand edit) must fail the drift gate.
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read emitted file: %v", err)
	}
	if err := os.WriteFile(path, append(data, []byte("{\"stray\":true}\n")...), 0o644); err != nil {
		t.Fatalf("mutate file: %v", err)
	}
	checkErr := spec.Check(path)
	if checkErr == nil {
		t.Fatal("Check on a drifted file = nil, want a drift error")
	}
	var mismatch *spec.MismatchError
	if !errors.As(checkErr, &mismatch) {
		t.Fatalf("Check error type = %T, want *spec.MismatchError (%v)", checkErr, checkErr)
	}
	if mismatch.FirstDiff <= 0 {
		t.Errorf("FirstDiff = %d, want a 1-based line number", mismatch.FirstDiff)
	}

	// Re-emitting restores the gate.
	if _, err := spec.Emit(path); err != nil {
		t.Fatalf("re-Emit: %v", err)
	}
	if err := spec.Check(path); err != nil {
		t.Fatalf("Check after re-Emit = %v, want nil", err)
	}
}

func TestCheckMissingFile(t *testing.T) {
	if err := spec.Check(filepath.Join(t.TempDir(), "nope.json")); err == nil {
		t.Fatal("Check on a missing file = nil, want an error")
	}
}

// TestCommittedSpecInSync is the in-repo guard: the committed contract must
// match what the current handlers describe (the CLI gate runs the same check).
func TestCommittedSpecInSync(t *testing.T) {
	if err := spec.Check(filepath.Join("..", "..", "api", "openapi.json")); err != nil {
		t.Fatalf("committed OpenAPI document is stale: %v", err)
	}
}
