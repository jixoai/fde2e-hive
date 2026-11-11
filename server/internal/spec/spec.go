// Package spec emits and checks the committed OpenAPI contract.
//
// The document is derived from the real huma registrations (code-first), so
// this is a drift gate, not a generator input: `spec emit` rewrites the
// committed file, `spec check` fails when the committed file differs from what
// the current handlers describe.
package spec

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/jixoai/fde2e-hive/server/internal/httpapi"
)

// DefaultPath is the committed contract, relative to the server module root.
const DefaultPath = "api/openapi.json"

// MismatchError describes a drift-gate failure.
type MismatchError struct {
	Path       string
	ByteOffset int
	FirstDiff  int
	Want, Have string
}

func (e *MismatchError) Error() string {
	context := fmt.Sprintf("want %q, have %q", e.Want, e.Have)
	if e.Want == "" && e.Have == "" {
		context = "content differs at the end of the file (extra or missing bytes)"
	}
	return fmt.Sprintf("spec drift: %s differs from the generated contract (byte %d, line %d: %s); run `hive spec emit` and commit the result",
		e.Path, e.ByteOffset, e.FirstDiff, context)
}

// Render returns the contract bytes exactly as they are committed.
func Render() ([]byte, error) {
	return httpapi.OpenAPIDocument()
}

// Emit regenerates the contract file.
func Emit(path string) (int, error) {
	if path == "" {
		path = DefaultPath
	}
	data, err := Render()
	if err != nil {
		return 0, fmt.Errorf("render OpenAPI document: %w", err)
	}
	if dir := filepath.Dir(path); dir != "." && dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return 0, fmt.Errorf("create %s: %w", dir, err)
		}
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return 0, fmt.Errorf("write %s: %w", path, err)
	}
	return len(data), nil
}

// Check compares the committed file with the generated document. It returns
// nil when the file is byte-identical (ignoring no whitespace: the emitter is
// deterministic and the file must match exactly).
func Check(path string) error {
	if path == "" {
		path = DefaultPath
	}
	want, err := Render()
	if err != nil {
		return fmt.Errorf("render OpenAPI document: %w", err)
	}
	have, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read committed contract %s: %w (run `hive spec emit` from the server module root)", path, err)
	}
	if bytes.Equal(have, want) {
		return nil
	}

	// Locate the first differing byte and translate it into a line number so
	// the error points at something actionable.
	offset, wantLine, haveLine := firstDifference(want, have)
	return &MismatchError{
		Path:       path,
		ByteOffset: offset,
		FirstDiff:  bytes.Count(want[:offset], []byte("\n")) + 1,
		Want:       wantLine,
		Have:       haveLine,
	}
}

// firstDifference returns the first byte offset where want and have differ
// (len(want) when want is a strict prefix) plus the trimmed line content at
// that offset for both sides.
func firstDifference(want, have []byte) (int, string, string) {
	limit := len(want)
	if len(have) < limit {
		limit = len(have)
	}
	offset := 0
	for offset < limit && want[offset] == have[offset] {
		offset++
	}
	return offset, lineAt(want, offset), lineAt(have, offset)
}

func lineAt(data []byte, offset int) string {
	if offset > len(data) {
		offset = len(data)
	}
	start := bytes.LastIndexByte(data[:offset], '\n') + 1
	end := len(data)
	if next := bytes.IndexByte(data[offset:], '\n'); next >= 0 {
		end = offset + next
	}
	return strings.TrimSpace(string(data[start:end]))
}
