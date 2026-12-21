package export

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Format is one supported export document type.
type Format string

const (
	FormatCSV  Format = "csv"
	FormatXLSX Format = "xlsx"
	FormatHTML Format = "html"
	FormatPDF  Format = "pdf"
	FormatPNG  Format = "png"
)

// Formats lists the accepted format values in menu order.
var Formats = []Format{FormatCSV, FormatXLSX, FormatHTML, FormatPDF, FormatPNG}

// ErrUnsupportedFormat is returned for an unknown format request.
var ErrUnsupportedFormat = errors.New("export: unsupported format")

// ErrTooManyForPNG bounds the raster document to a size that fits the service
// memory budget and PNG's 31-bit dimension limit.
var ErrTooManyForPNG = errors.New("export: too many leads for PNG")

// ErrTooManyLeads rejects an export whose row count exceeds the format's
// budget. The cap is enforced before rendering so a large filter cannot pin
// CPU/memory on the API process.
var ErrTooManyLeads = errors.New("export: too many leads")

// MaxPNGLeads is the cap for the raster export (each lead card is ~350pt high
// at 768pt width, 2x raster => 1536px wide; 200 leads stays under 32760px).
const MaxPNGLeads = 120

// MaxLeadsFor returns the per-format row budget. PNG is a single long raster,
// PDF lays out every card synchronously, and the tabular formats stay bounded
// but generous enough for a full audit export.
func MaxLeadsFor(format Format) int {
	switch format {
	case FormatPNG:
		return MaxPNGLeads
	case FormatPDF:
		return 300
	default:
		return 5000
	}
}

// ParseFormat normalizes a query value; empty means CSV (the legacy default).
func ParseFormat(raw string) (Format, error) {
	value := strings.ToLower(strings.TrimSpace(raw))
	if value == "" {
		return FormatCSV, nil
	}
	for _, format := range Formats {
		if string(format) == value {
			return format, nil
		}
	}
	return "", fmt.Errorf("%w: %s", ErrUnsupportedFormat, value)
}

// ContentType is the HTTP Content-Type for a format.
func (f Format) ContentType() string {
	switch f {
	case FormatCSV:
		return "text/csv; charset=utf-8"
	case FormatXLSX:
		return "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
	case FormatHTML:
		return "text/html; charset=utf-8"
	case FormatPDF:
		return "application/pdf"
	case FormatPNG:
		return "image/png"
	default:
		return "application/octet-stream"
	}
}

// Extension returns the filename suffix (without the dot).
func (f Format) Extension() string {
	switch f {
	case FormatCSV:
		return "csv"
	case FormatXLSX:
		return "xlsx"
	case FormatHTML:
		return "html"
	case FormatPDF:
		return "pdf"
	case FormatPNG:
		return "png"
	default:
		return "bin"
	}
}

// Document is the format-neutral input shared by every renderer.
type Document struct {
	Leads   []Lead
	Summary Summary
	Filter  Filter
	Theme   Theme
	Now     time.Time
	// CSV renders the legacy 18-column contract from the original rows; other
	// formats use Leads. Stored as raw rows so CSV keeps its byte-exact shape.
	CSV []byte
}

// NewDocument assembles the document from stored submissions (already filtered
// and ordered by the caller).
func NewDocument(items []Submission, filter Filter, csvPayload []byte, now time.Time) Document {
	leads := LeadsFromSubmissions(items)
	if now.IsZero() {
		now = time.Now()
	}
	return Document{
		Leads:   leads,
		Summary: Summarize(leads),
		Filter:  filter,
		Theme:   Light,
		Now:     now,
		CSV:     csvPayload,
	}
}

// Render dispatches to the format renderer.
func (d Document) Render(format Format) ([]byte, error) {
	if max := MaxLeadsFor(format); max > 0 && len(d.Leads) > max {
		return nil, fmt.Errorf("%w: %s supports at most %d leads", ErrTooManyLeads, format, max)
	}
	switch format {
	case FormatCSV:
		return d.CSV, nil
	case FormatXLSX:
		return RenderXLSX(d)
	case FormatHTML:
		return RenderHTML(d)
	case FormatPDF:
		return RenderPDF(d)
	case FormatPNG:
		return RenderPNG(d)
	default:
		return nil, fmt.Errorf("%w: %s", ErrUnsupportedFormat, format)
	}
}

// Filename builds the attachment name: fde2e-leads-<UTC date>.<ext>.
func Filename(format Format, now time.Time) string {
	if now.IsZero() {
		now = time.Now()
	}
	return "fde2e-leads-" + now.UTC().Format("2006-01-02") + "." + format.Extension()
}

// buffer helper shared by renderers.
func newBuffer() *bytes.Buffer { return &bytes.Buffer{} }
