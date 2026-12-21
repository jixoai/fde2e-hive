package export

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"encoding/json"
	"errors"
	"image/png"
	"io"
	"strings"
	"testing"
	"time"
)

func sampleItems() []Submission {
	payload := func(v any) []byte {
		b, _ := json.Marshal(v)
		return b
	}
	at := time.Date(2026, 12, 21, 4, 27, 35, 0, time.UTC)
	return []Submission{
		{
			ID: "e7ac66a4-08cf-4a8a-b131-febe1b084142", Source: "form", Company: "曲睿",
			Industry: "个人联系", ContactName: "曲睿", Contact: "13926967113", Status: "new", CreatedAt: at,
			Payload: payload(map[string]any{
				"openA": "AI获客", "openB": "page=contact-personal;mode=personal",
				"profileCompany": "", "profileRole": "", "profileIndustry": "",
			}),
		},
		{
			ID: "c5561f28-a948-44dd-89f6-092b6b27fe03", Source: "form", Company: "橙医健康科技（珠海）有限公司",
			Industry: "大健康", ContactName: "魏科", Contact: "13823058162", Status: "reached", CreatedAt: at.Add(-time.Hour),
			Payload: payload(map[string]any{
				"openA":       "[联系页 v3 · 12 问]\n1 公司名称：橙医健康科技（珠海）有限公司\n2 所属行业：大健康",
				"openB":       "page=contact-v3;qs=12",
				"scale":       "20–100 人",
				"topics":      []string{"获客营销：内容制作慢、获客成本高"},
				"depts":       []map[string]any{{"name": "销售部", "headcount": 12}, {"name": "总经办", "headcount": 0}},
				"painPoints":  []map[string]any{{"task": "核算考勤", "freq": "每周", "hours": "3"}},
				"humanReview": "工资表必须人工复核",
				"expectation": "希望考勤与工资自动化",
			}),
		},
		{
			ID: "00000000-0000-4000-8000-000000000001", Source: "email", Company: "<script>alert(1)</script>",
			Industry: "测试</td>", ContactName: "A & B", Contact: "x@example.com", Status: "archived", CreatedAt: at,
			Payload: payload(map[string]any{"openA": "<img src=x onerror=alert(1)>", "openB": "page=contact-v3"}),
		},
	}
}

func sampleDocument() Document {
	items := sampleItems()
	return NewDocument(items, Filter{Status: "new", Type: "personal"}, []byte("id\r\n"), time.Date(2026, 12, 21, 7, 0, 0, 0, time.UTC))
}

func TestLeadFromSubmissionPersonalAndCompany(t *testing.T) {
	items := sampleItems()
	personal := LeadFromSubmission(items[0])
	if personal.Kind != KindPersonal || personal.Name != "曲睿" || personal.Message != "AI获客" {
		t.Fatalf("personal lead = %+v", personal)
	}
	if got := personal.ProfileEntries(); len(got) != 0 {
		t.Errorf("empty profile should yield no entries: %v", got)
	}
	company := LeadFromSubmission(items[1])
	if company.Kind != KindCompany || company.Name != "橙医健康科技（珠海）有限公司" {
		t.Fatalf("company lead = %+v", company)
	}
	if len(company.Depts) != 2 || company.Depts[0].Headcount != "12" || company.Depts[1].HasHeadcount() {
		t.Errorf("depts = %+v", company.Depts)
	}
	if len(company.Pains) != 1 || company.Pains[0].Task != "核算考勤" {
		t.Errorf("pains = %+v", company.Pains)
	}
	if company.HumanReview != "工资表必须人工复核" || company.Expectation != "希望考勤与工资自动化" {
		t.Errorf("review/expectation = %q / %q", company.HumanReview, company.Expectation)
	}
}

func TestPageSourceLabel(t *testing.T) {
	cases := map[string]string{
		"page=contact-personal;mode=personal;t=179": "联系页 · 个人版",
		"page=contact-v3;qs=12;t=179":               "联系页 v3 · 12 问",
		"page=contact":                              "联系页",
		"":                                          "—",
		"utm_source=wechat":                         "—",
		"mode=personal;t=179":                       "—",
	}
	for openB, want := range cases {
		if got := PageSourceLabel(openB); got != want {
			t.Errorf("PageSourceLabel(%q) = %q, want %q", openB, got, want)
		}
	}
}

func TestSummarizeAndFilterDescribe(t *testing.T) {
	doc := sampleDocument()
	if doc.Summary.Total != 3 || doc.Summary.Personal != 1 || doc.Summary.Company != 2 {
		t.Errorf("summary = %+v", doc.Summary)
	}
	if doc.Summary.ByStatus["new"] != 1 || doc.Summary.ByStatus["archived"] != 1 {
		t.Errorf("by status = %v", doc.Summary.ByStatus)
	}
	if got := (Filter{Status: "won", Type: "company", Query: "acme", IDs: 2}).Describe(); !strings.Contains(got, "类型：企业") || !strings.Contains(got, "状态：已成交") || !strings.Contains(got, "关键词：acme") || !strings.Contains(got, "已选 2 条") {
		t.Errorf("describe = %q", got)
	}
	if got := (Filter{}).Describe(); got != "全部线索" {
		t.Errorf("empty filter describe = %q", got)
	}
}

func TestParseFormatAndMetadata(t *testing.T) {
	f, err := ParseFormat("")
	if err != nil || f != FormatCSV {
		t.Fatalf("empty format = %q, %v", f, err)
	}
	if _, err := ParseFormat("docx"); !errors.Is(err, ErrUnsupportedFormat) {
		t.Errorf("unknown format err = %v", err)
	}
	wantTypes := map[Format]string{
		FormatCSV:  "text/csv; charset=utf-8",
		FormatXLSX: "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
		FormatHTML: "text/html; charset=utf-8",
		FormatPDF:  "application/pdf",
		FormatPNG:  "image/png",
	}
	for format, ct := range wantTypes {
		if format.ContentType() != ct {
			t.Errorf("%s content type = %q", format, format.ContentType())
		}
	}
	if name := Filename(FormatPDF, time.Date(2026, 12, 21, 23, 0, 0, 0, time.UTC)); name != "fde2e-leads-2026-12-21.pdf" {
		t.Errorf("filename = %q", name)
	}
}

func TestHTMLExportEscapesAndCarriesFields(t *testing.T) {
	doc := sampleDocument()
	out, err := RenderHTML(doc)
	if err != nil {
		t.Fatalf("RenderHTML: %v", err)
	}
	html := string(out)
	for _, want := range []string{"<!doctype html>", "联系线索汇总", "曲睿", "AI获客", "橙医健康科技（珠海）有限公司", "销售部 · 12 人", "核算考勤", "工资表必须人工复核", "masthead", "class=\"masonry\"", "columns:3 320px"} {
		if !strings.Contains(html, want) {
			t.Errorf("html missing %q", want)
		}
	}
	for _, banned := range []string{"未填写部门结构", "未填写繁琐任务", "未填写公司 / 职务 / 行业画像", "grid-template-columns:repeat(auto-fill"} {
		if strings.Contains(html, banned) {
			t.Errorf("html still contains %q", banned)
		}
	}
	for _, banned := range []string{"<script>alert(1)</script>", "<img src=x", "<script>"} {
		if strings.Contains(html, banned) {
			t.Errorf("html contains unescaped input %q", banned)
		}
	}
	if !strings.Contains(html, "&lt;script&gt;alert(1)&lt;/script&gt;") {
		t.Errorf("escaped script text should be present verbatim")
	}
	if n := strings.Count(html, "邮件来信"); n != 1 {
		t.Errorf("email source appears %d times, want 1 (card foot only)", n)
	}
	rhythm := strings.Index(html, ".card>*+*{margin-top:12px}")
	for _, reset := range []string{".lead-name{margin:0", ".lead-meta{margin:0", ".block{margin:0", ".facts{margin:0"} {
		if idx := strings.Index(html, reset); idx > rhythm {
			t.Errorf("card rhythm rule must come after %q to win on specificity", reset)
		}
	}
	if strings.Contains(html, "<link") || strings.Contains(html, "http://") || strings.Contains(html, "https://") {
		t.Errorf("standalone HTML must not depend on external resources")
	}
}

func TestXLSXExportStructure(t *testing.T) {
	doc := sampleDocument()
	out, err := RenderXLSX(doc)
	if err != nil {
		t.Fatalf("RenderXLSX: %v", err)
	}
	if !bytes.HasPrefix(out, []byte("PK")) {
		t.Fatalf("xlsx is not a zip archive")
	}
	reader, err := newZipReader(out)
	if err != nil {
		t.Fatalf("open zip: %v", err)
	}
	names := map[string]string{}
	for _, name := range reader.fileNames() {
		names[name] = string(reader.read(name))
	}
	if _, ok := names["xl/workbook.xml"]; !ok {
		t.Fatalf("workbook.xml missing: %v", reader.fileNames())
	}
	if !strings.Contains(names["xl/workbook.xml"], "线索") || !strings.Contains(names["xl/workbook.xml"], "汇总") {
		t.Errorf("workbook sheets missing: %s", names["xl/workbook.xml"])
	}
	all := ""
	for _, content := range names {
		all += content
	}
	for _, want := range []string{"提交时间", "曲睿", "橙医健康科技（珠海）有限公司", "未处理", "已跟进", "已归档", "状态图例", "联系页 · 个人版", "联系页 v3 · 12 问"} {
		if !strings.Contains(all, want) {
			t.Errorf("xlsx missing %q", want)
		}
	}
	if strings.Contains(all, "page=contact-personal") || strings.Contains(all, "page=contact-v3") {
		t.Errorf("xlsx 页面来源 leaked the raw openB tracking token")
	}
	// Formula neutralization: a value starting with "=" must be prefixed with '.
	if strings.Contains(all, ">=") && !strings.Contains(all, "'=") {
		t.Errorf("formula-like cell not neutralized")
	}
	// Print setup: the 20-column ledger prints landscape across two pages wide;
	// the summary sheet stays portrait on A4.
	leadsSheet := names["xl/worksheets/sheet1.xml"]
	for _, want := range []string{`orientation="landscape"`, `fitToWidth="2"`, `fitToPage=`, `paperSize="9"`} {
		if !strings.Contains(leadsSheet, want) {
			t.Errorf("leads sheet missing print setting %q", want)
		}
	}
	summarySheet := names["xl/worksheets/sheet2.xml"]
	if !strings.Contains(summarySheet, `orientation="portrait"`) || !strings.Contains(summarySheet, `fitToWidth="1"`) {
		t.Errorf("summary sheet print settings missing: %s", summarySheet)
	}
}

func TestPDFExportHasVectorTextAndPages(t *testing.T) {
	doc := sampleDocument()
	out, err := RenderPDF(doc)
	if err != nil {
		t.Fatalf("RenderPDF: %v", err)
	}
	if !bytes.HasPrefix(out, []byte("%PDF-")) {
		t.Fatalf("not a PDF")
	}
	if !bytes.Contains(out, []byte("%%EOF")) {
		t.Errorf("PDF missing EOF marker")
	}
	if bytes.Count(out, []byte("/Type/Page")) < 1 {
		t.Errorf("PDF missing page objects")
	}
	// The layout must produce at least one page even for an empty result set.
	empty, err := RenderPDF(NewDocument(nil, Filter{}, []byte("id\r\n"), time.Date(2026, 12, 21, 7, 0, 0, 0, time.UTC)))
	if err != nil || !bytes.HasPrefix(empty, []byte("%PDF-")) {
		t.Fatalf("empty pdf = %v", err)
	}
}

func TestPNGExportPadDimensionsAndDecodes(t *testing.T) {
	doc := sampleDocument()
	doc.Filter = Filter{}
	out, err := RenderPNG(doc)
	if err != nil {
		t.Fatalf("RenderPNG: %v", err)
	}
	if !bytes.HasPrefix(out, []byte{0x89, 'P', 'N', 'G'}) {
		t.Fatalf("not a PNG")
	}
	img, err := png.Decode(bytes.NewReader(out))
	if err != nil {
		t.Fatalf("png decode: %v", err)
	}
	bounds := img.Bounds()
	if bounds.Dx() != 1536 {
		t.Errorf("PNG width = %d, want 1536 (Pad 768pt × 2x)", bounds.Dx())
	}
	if bounds.Dy() <= 0 || bounds.Dy() > MaxPNGHeightPx {
		t.Errorf("PNG height = %d out of range", bounds.Dy())
	}
	// Background pixel and card pixel sanity.
	r, g, b, _ := img.At(2, 2).RGBA()
	if r>>8 < 200 || g>>8 < 200 || b>>8 < 200 {
		t.Errorf("background pixel = %d,%d,%d, want daylight bg", r>>8, g>>8, b>>8)
	}
	// The right footer (count / filter) must be visible, not clipped off-canvas.
	dark := 0
	for y := bounds.Max.Y - 120; y < bounds.Max.Y; y++ {
		for x := bounds.Dx() * 3 / 4; x < bounds.Dx(); x++ {
			r, g, b, _ := img.At(x, y).RGBA()
			if r>>8 < 210 && g>>8 < 210 && b>>8 < 210 {
				dark++
			}
		}
	}
	if dark < 20 {
		t.Errorf("right footer has only %d dark pixels, want visible text", dark)
	}
	// The final scanline must be clean page background, not stale band pixels.
	for x := 0; x < bounds.Dx(); x += 97 {
		r, g, b, _ := img.At(x, bounds.Max.Y-1).RGBA()
		if r>>8 != 228 || g>>8 != 230 || b>>8 != 235 {
			t.Errorf("last row pixel (%d,%d) = %d,%d,%d, want page bg", x, bounds.Max.Y-1, r>>8, g>>8, b>>8)
			break
		}
	}
	// Verify the PNG's IHDR matches what we claimed and zlib stream is intact.
	width, height, err := parsePNGHeader(out)
	if err != nil || width != bounds.Dx() || height != bounds.Dy() {
		t.Errorf("IHDR = %dx%d (%v), bounds %dx%d", width, height, err, bounds.Dx(), bounds.Dy())
	}
	if err := verifyPNGStream(out); err != nil {
		t.Errorf("PNG stream invalid: %v", err)
	}
}

func TestPNGExportRejectsTooManyLeads(t *testing.T) {
	items := make([]Submission, MaxPNGLeads+1)
	for i := range items {
		items[i] = Submission{ID: "id", Status: "new", CreatedAt: time.Now()}
	}
	doc := NewDocument(items, Filter{}, nil, time.Now())
	// NewDocument does not enforce the cap; Render (the HTTP path) does.
	_, err := doc.Render(FormatPNG)
	if !errors.Is(err, ErrTooManyLeads) {
		t.Errorf("err = %v, want ErrTooManyLeads", err)
	}
}

func TestPDFExportRejectsTooManyLeads(t *testing.T) {
	items := make([]Submission, MaxLeadsFor(FormatPDF)+1)
	for i := range items {
		items[i] = Submission{ID: "id", Status: "new", CreatedAt: time.Now()}
	}
	doc := NewDocument(items, Filter{}, nil, time.Now())
	if _, err := doc.Render(FormatPDF); !errors.Is(err, ErrTooManyLeads) {
		t.Errorf("err = %v, want ErrTooManyLeads", err)
	}
}

func TestMailFormHTMLEscapesAndIncludesFields(t *testing.T) {
	items := sampleItems()
	personalHTML := MailFormHTML(LeadFromSubmission(items[0]), time.Date(2026, 12, 21, 7, 0, 0, 0, time.UTC))
	for _, want := range []string{"<!doctype html>", "FDE2E™ Hive", "个人联系", "AI获客", "留言", "13926967113", "曲睿", "未处理"} {
		if !strings.Contains(personalHTML, want) {
			t.Errorf("personal mail missing %q", want)
		}
	}
	if strings.Contains(personalHTML, "<style") || strings.Contains(personalHTML, "var(--") {
		t.Errorf("mail HTML must be inline-style only (no <style> or CSS variables)")
	}
	companyHTML := MailFormHTML(LeadFromSubmission(items[1]), time.Now())
	for _, want := range []string{"诊断摘要", "销售部 · 12 人", "核算考勤", "必须人审", "希望考勤与工资自动化", "已跟进"} {
		if !strings.Contains(companyHTML, want) {
			t.Errorf("company mail missing %q", want)
		}
	}
	evilHTML := MailFormHTML(LeadFromSubmission(items[2]), time.Now())
	if strings.Contains(evilHTML, "<script>alert(1)</script>") || strings.Contains(evilHTML, "<img src=x") {
		t.Errorf("mail HTML leaked unescaped user input")
	}
	if !strings.Contains(evilHTML, "&lt;script&gt;alert(1)&lt;/script&gt;") {
		t.Errorf("escaped script should be present")
	}
}

func TestMailForwardHTML(t *testing.T) {
	out := MailForwardHTML("李雷", "lead@example.com", "合作<script>咨询", "2026-12-17T08:00:00Z", "第一行\n<b>粗体</b>", "contact@fde2e.com", time.Now())
	for _, want := range []string{"邮件来信", "合作&lt;script&gt;咨询", "lead@example.com", "李雷", "第一行", "&lt;b&gt;粗体&lt;/b&gt;", "contact@fde2e.com", "附件一期不转发"} {
		if !strings.Contains(out, want) {
			t.Errorf("forward mail missing %q", want)
		}
	}
	if strings.Contains(out, "<b>粗体</b>") || strings.Contains(out, "<script>") {
		t.Errorf("forward mail leaked raw HTML")
	}
	if strings.Contains(out, "<style") || strings.Contains(out, "var(--") {
		t.Errorf("forward mail must be inline-style only")
	}
}

// --- small test helpers (zip and png stream introspection) ---

type zipReader struct{ files map[string][]byte }

func newZipReader(data []byte) (*zipReader, error) {
	// Minimal ZIP reader for stored/deflated entries using the stdlib archive/zip.
	return readZip(data)
}

func (z *zipReader) fileNames() []string {
	out := make([]string, 0, len(z.files))
	for name := range z.files {
		out = append(out, name)
	}
	return out
}

func (z *zipReader) read(name string) []byte { return z.files[name] }

func parsePNGHeader(data []byte) (int, int, error) {
	if len(data) < 24 {
		return 0, 0, io.ErrUnexpectedEOF
	}
	width := int(binary.BigEndian.Uint32(data[16:20]))
	height := int(binary.BigEndian.Uint32(data[20:24]))
	return width, height, nil
}

func verifyPNGStream(data []byte) error {
	offset := 8
	var idat bytes.Buffer
	for offset+8 <= len(data) {
		length := int(binary.BigEndian.Uint32(data[offset : offset+4]))
		kind := string(data[offset+4 : offset+8])
		body := data[offset+8 : offset+8+length]
		if kind == "IDAT" {
			idat.Write(body)
		}
		if kind == "IEND" {
			break
		}
		offset += 12 + length
	}
	if idat.Len() == 0 {
		return io.ErrUnexpectedEOF
	}
	zr, err := zlib.NewReader(&idat)
	if err != nil {
		return err
	}
	defer zr.Close()
	n, err := io.Copy(io.Discard, zr)
	if err != nil {
		return err
	}
	width, height, err := parsePNGHeader(data)
	if err != nil {
		return err
	}
	if want := int64(height) * (1 + int64(width)*3); n != want {
		return errors.New("decoded scanline bytes mismatch")
	}
	return nil
}

func TestXLSXNeutralizesFormulaCells(t *testing.T) {
	items := []Submission{
		{ID: "11111111-1111-4111-8111-111111111111", Source: "form", Company: "=1+1", Industry: "x",
			Contact: "\u00a0=cmd", Status: "new", CreatedAt: time.Now()},
	}
	out, err := RenderXLSX(NewDocument(items, Filter{}, nil, time.Now()))
	if err != nil {
		t.Fatalf("RenderXLSX: %v", err)
	}
	reader, err := newZipReader(out)
	if err != nil {
		t.Fatalf("open zip: %v", err)
	}
	all := ""
	for _, name := range reader.fileNames() {
		all += string(reader.read(name))
	}
	// excelize XML-escapes the apostrophe and drops the leading NBSP; the
	// apostrophe prefix is what keeps both cells literal in Excel.
	for _, want := range []string{"&#39;=1+1", "&#39;=cmd"} {
		if !strings.Contains(all, want) {
			t.Errorf("xlsx missing neutralized cell %q", want)
		}
	}
}
