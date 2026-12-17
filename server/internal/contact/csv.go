package contact

import (
	"bytes"
	"encoding/csv"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// CSVHeader is the legacy fde2e-core 18-column export contract (English keys,
// raw status values, UTC second precision). The proposal promised to keep it
// stable so existing spreadsheet templates and importers do not shift columns.
var CSVHeader = []string{
	"id", "created_at", "status", "company", "industry", "contact_name", "contact",
	"depts", "painPoints", "humanReview", "expectation", "scale", "topics",
	"openA", "openB", "profileCompany", "profileRole", "profileIndustry",
}

// csvBOM keeps Excel/Sheets from decoding the Chinese header as latin-1.
const csvBOM = "\ufeff"

// RenderCSV renders submissions as an 18-column UTF-8 CSV document with BOM.
func RenderCSV(items []Submission) []byte {
	var buf bytes.Buffer
	buf.WriteString(csvBOM)
	writer := csv.NewWriter(&buf)
	writer.UseCRLF = true
	_ = writer.Write(CSVHeader)
	for _, item := range items {
		writeCSVRow(writer, csvRow(item))
	}
	writer.Flush()
	return buf.Bytes()
}

func csvRow(item Submission) []string {
	fields := item.Fields()
	return []string{
		item.ID,
		formatLegacyTime(item.CreatedAt),
		item.Status,
		item.Company,
		item.Industry,
		item.ContactName,
		item.Contact,
		csvDeptsCell(fields.Depts),
		csvPainPointsCell(fields.PainPoints),
		csvAnyText(fields.HumanReview),
		csvAnyText(fields.Expectation),
		fields.Scale,
		strings.Join(fields.Topics, "; "),
		fields.OpenA,
		fields.OpenB,
		fields.ProfileCompany,
		fields.ProfileRole,
		fields.ProfileIndustry,
	}
}

// formatLegacyTime keeps the old fde2e-core export shape (UTC, second
// precision, space separator) so existing spreadsheet importers keep working.
func formatLegacyTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format("2006-01-02 15:04:05")
}

func csvDeptsCell(items []map[string]any) string {
	parts := make([]string, 0, len(items))
	for _, item := range items {
		parts = append(parts, csvAnyText(item["name"])+"("+csvAnyText(item["headcount"])+")")
	}
	return strings.Join(parts, "; ")
}

func csvPainPointsCell(items []map[string]any) string {
	parts := make([]string, 0, len(items))
	for _, item := range items {
		fields := make([]string, 0, 3)
		for _, key := range []string{"task", "freq"} {
			if csvTruthy(item[key]) {
				fields = append(fields, csvAnyText(item[key]))
			}
		}
		if csvTruthy(item["hours"]) {
			fields = append(fields, csvAnyText(item["hours"])+"h/周")
		}
		parts = append(parts, strings.Join(fields, "/"))
	}
	return strings.Join(parts, "; ")
}

func csvTruthy(value any) bool {
	switch v := value.(type) {
	case nil:
		return false
	case string:
		return v != ""
	case bool:
		return v
	case float64:
		return v != 0
	default:
		return true
	}
}

func csvAnyText(value any) string {
	switch v := value.(type) {
	case nil:
		return ""
	case string:
		return v
	case bool:
		if v {
			return "true"
		}
		return "false"
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	default:
		return fmt.Sprint(v)
	}
}

// csvSafe neutralizes spreadsheet formulas before quoting. A cell whose first
// non-whitespace/non-control rune is = + - @ would be evaluated by Excel; the
// leading apostrophe keeps it literal. Whitespace and control prefixes are
// skipped because Excel ignores them when deciding a cell is a formula.
func csvSafe(raw string) string {
	trimmed := strings.TrimLeftFunc(raw, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r) || unicode.Is(unicode.Cf, r)
	})
	if trimmed == "" {
		return raw
	}
	switch trimmed[0] {
	case '=', '+', '-', '@':
		return "'" + raw
	}
	return raw
}

// writeCSVRow is the single quoting/neutralization point (used with
// encoding/csv in RenderCSV via csvRowSafe). Kept separate for tests.
func writeCSVRow(writer *csv.Writer, cells []string) {
	safe := make([]string, len(cells))
	for i, cell := range cells {
		safe[i] = csvSafe(cell)
	}
	_ = writer.Write(safe)
}
