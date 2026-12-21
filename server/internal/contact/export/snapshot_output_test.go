package export

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestRenderSnapshotArtifacts regenerates HTML/XLSX/PDF/PNG and mail samples
// from a captured contact_submissions JSON snapshot when EXPORT_SNAPSHOT_IN and
// EXPORT_SNAPSHOT_OUT are set. It is the reproducible QA generator for
// qa/contact-export-formats (skipped in normal `go test ./...`).
func TestRenderSnapshotArtifacts(t *testing.T) {
	in := os.Getenv("EXPORT_SNAPSHOT_IN")
	out := os.Getenv("EXPORT_SNAPSHOT_OUT")
	if in == "" || out == "" {
		t.Skip("EXPORT_SNAPSHOT_IN / EXPORT_SNAPSHOT_OUT not set")
	}
	raw, err := os.ReadFile(in)
	if err != nil {
		t.Fatalf("read snapshot: %v", err)
	}
	var rows []struct {
		ID          string          `json:"id"`
		Source      string          `json:"source"`
		Company     string          `json:"company"`
		Industry    string          `json:"industry"`
		ContactName string          `json:"contact_name"`
		Contact     string          `json:"contact"`
		Payload     json.RawMessage `json:"payload"`
		Status      string          `json:"status"`
		CreatedAt   time.Time       `json:"created_at"`
	}
	if err := json.Unmarshal(raw, &rows); err != nil {
		t.Fatalf("parse snapshot: %v", err)
	}
	items := make([]Submission, 0, len(rows))
	for _, r := range rows {
		items = append(items, Submission{
			ID: r.ID, Source: r.Source, Company: r.Company, Industry: r.Industry,
			ContactName: r.ContactName, Contact: r.Contact, Payload: []byte(r.Payload),
			Status: r.Status, CreatedAt: r.CreatedAt,
		})
	}
	if err := os.MkdirAll(out, 0o755); err != nil {
		t.Fatalf("mkdir out: %v", err)
	}
	now := time.Date(2026, 12, 21, 7, 0, 0, 0, time.UTC)
	doc := NewDocument(items, Filter{}, []byte("id\r\n"), now)
	for _, format := range Formats[1:] {
		payload, renderErr := doc.Render(format)
		if renderErr != nil {
			t.Fatalf("render %s: %v", format, renderErr)
		}
		if err := os.WriteFile(filepath.Join(out, Filename(format, now)), payload, 0o644); err != nil {
			t.Fatalf("write %s: %v", format, err)
		}
	}
	leads := LeadsFromSubmissions(items)
	if len(leads) > 0 {
		_ = os.WriteFile(filepath.Join(out, "mail-personal.html"), []byte(MailFormHTML(leads[0], now)), 0o644)
	}
	for _, lead := range leads {
		if lead.Kind == KindCompany {
			_ = os.WriteFile(filepath.Join(out, "mail-company.html"), []byte(MailFormHTML(lead, now)), 0o644)
			break
		}
	}
	_ = os.WriteFile(filepath.Join(out, "mail-forward.html"), []byte(MailForwardHTML(
		"李雷", "lead@example.com", "合作咨询：AI 客服接入", "2026-12-21T06:12:00Z",
		"你好，我们想了解 AI 客服接入方案。\n<请把报价单发我一份>", "contact@fde2e.com", now)), 0o644)
}
