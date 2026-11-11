// Package output renders command results as JSON, YAML or aligned tables.
package output

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
	"text/tabwriter"
)

// JSON writes indented JSON with HTML escaping disabled and a trailing
// newline. Keys are sorted by encoding/json, which keeps golden outputs stable.
func JSON(w io.Writer, value any) error {
	encoder := json.NewEncoder(w)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	return encoder.Encode(value)
}

// YAML writes YAML. json.Number values are converted to native numbers first
// so they do not end up quoted.
func YAML(w io.Writer, value any) error {
	payload, err := yamlMarshal(normalizeNumbers(value))
	if err != nil {
		return fmt.Errorf("编码 YAML 失败：%w", err)
	}
	if _, err := w.Write(payload); err != nil {
		return err
	}
	return nil
}

// Table writes an aligned table with a header row.
func Table(w io.Writer, headers []string, rows [][]string) error {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	if _, err := fmt.Fprintln(tw, strings.Join(sanitizeCells(headers), "\t")); err != nil {
		return err
	}
	for _, row := range rows {
		if _, err := fmt.Fprintln(tw, strings.Join(sanitizeCells(row), "\t")); err != nil {
			return err
		}
	}
	return tw.Flush()
}

// DecodeAny decodes JSON preserving number literals as json.Number.
func DecodeAny(payload []byte) (any, error) {
	decoder := json.NewDecoder(bytes.NewReader(payload))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return nil, fmt.Errorf("响应不是合法 JSON：%w", err)
	}
	return value, nil
}

// Decode decodes JSON into target preserving number literals.
func Decode(payload []byte, target any) error {
	decoder := json.NewDecoder(bytes.NewReader(payload))
	decoder.UseNumber()
	if err := decoder.Decode(target); err != nil {
		return fmt.Errorf("响应不是合法 JSON：%w", err)
	}
	return nil
}

// Cell renders a scalar for a table cell. nil and missing values become "-".
func Cell(value any) string {
	switch typed := value.(type) {
	case nil:
		return "-"
	case string:
		if typed == "" {
			return "-"
		}
		return typed
	case bool:
		return strconv.FormatBool(typed)
	case json.Number:
		return typed.String()
	case float64:
		return strconv.FormatFloat(typed, 'f', -1, 64)
	case int:
		return strconv.Itoa(typed)
	case int64:
		return strconv.FormatInt(typed, 10)
	default:
		return fmt.Sprintf("%v", typed)
	}
}

// Field reads a string field from a decoded JSON object.
func Field(object map[string]any, key string) string {
	value, ok := object[key]
	if !ok {
		return ""
	}
	return Cell(value)
}

// JoinScopes renders a scope array for a table cell.
func JoinScopes(value any) string {
	switch typed := value.(type) {
	case []any:
		parts := make([]string, 0, len(typed))
		for _, item := range typed {
			parts = append(parts, Cell(item))
		}
		if len(parts) == 0 {
			return "-"
		}
		return strings.Join(parts, ",")
	case []string:
		if len(typed) == 0 {
			return "-"
		}
		return strings.Join(typed, ",")
	default:
		return "-"
	}
}

func sanitizeCells(cells []string) []string {
	out := make([]string, len(cells))
	for i, cell := range cells {
		out[i] = strings.NewReplacer("\t", " ", "\n", " ", "\r", " ").Replace(cell)
	}
	return out
}

func normalizeNumbers(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		out := make(map[string]any, len(typed))
		for key, child := range typed {
			out[key] = normalizeNumbers(child)
		}
		return out
	case []any:
		out := make([]any, len(typed))
		for i, child := range typed {
			out[i] = normalizeNumbers(child)
		}
		return out
	case json.Number:
		if integer, err := typed.Int64(); err == nil {
			return integer
		}
		if float, err := typed.Float64(); err == nil {
			return float
		}
		return typed.String()
	default:
		return value
	}
}
