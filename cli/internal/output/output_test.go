package output

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestJSONIsStable(t *testing.T) {
	value, err := DecodeAny([]byte(`{"b":2,"a":[1,{"z":true}],"c":null}`))
	if err != nil {
		t.Fatalf("DecodeAny: %v", err)
	}
	var first bytes.Buffer
	if err := JSON(&first, value); err != nil {
		t.Fatalf("JSON: %v", err)
	}
	var second bytes.Buffer
	if err := JSON(&second, value); err != nil {
		t.Fatalf("JSON: %v", err)
	}
	if first.String() != second.String() {
		t.Fatal("JSON output is not stable")
	}
	if !strings.Contains(first.String(), "\"a\": [") {
		t.Fatalf("unexpected JSON:\n%s", first.String())
	}
	if strings.Contains(first.String(), "\\u003c") {
		t.Fatal("HTML escaping should be disabled")
	}
}

func TestYAMLConvertsNumbers(t *testing.T) {
	value, err := DecodeAny([]byte(`{"count":2,"items":[{"id":"a"}]}`))
	if err != nil {
		t.Fatalf("DecodeAny: %v", err)
	}
	var buffer bytes.Buffer
	if err := YAML(&buffer, value); err != nil {
		t.Fatalf("YAML: %v", err)
	}
	rendered := buffer.String()
	if !strings.Contains(rendered, "count: 2") {
		t.Fatalf("number was not rendered as a number:\n%s", rendered)
	}
}

func TestTableAlignsAndSanitizes(t *testing.T) {
	var buffer bytes.Buffer
	if err := Table(&buffer, []string{"A", "B"}, [][]string{{"one", "two"}, {"longer", "x\ty"}}); err != nil {
		t.Fatalf("Table: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(buffer.String()), "\n")
	if len(lines) != 3 {
		t.Fatalf("lines = %d, want 3:\n%s", len(lines), buffer.String())
	}
	if strings.Contains(buffer.String(), "\t") && !strings.Contains(lines[0], "A") {
		t.Fatalf("unexpected table: %s", buffer.String())
	}
	if strings.Contains(lines[2], "\t") {
		t.Fatalf("embedded tab not sanitized: %q", lines[2])
	}
}

func TestDecodeRejectsInvalidJSON(t *testing.T) {
	var target map[string]any
	if err := Decode([]byte("not json"), &target); err == nil {
		t.Fatal("invalid JSON should error")
	}
}

func TestCell(t *testing.T) {
	if got := Cell(nil); got != "-" {
		t.Fatalf("Cell(nil) = %q", got)
	}
	if got := Cell(""); got != "-" {
		t.Fatalf("Cell(empty) = %q", got)
	}
	if got := Cell(json.Number("42")); got != "42" {
		t.Fatalf("Cell(number) = %q", got)
	}
	if got := Cell(true); got != "true" {
		t.Fatalf("Cell(bool) = %q", got)
	}
}
