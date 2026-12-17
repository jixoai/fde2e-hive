package contact

import (
	"encoding/csv"
	"strings"
	"testing"
	"time"
)

func decodeCSV(t *testing.T, raw []byte) [][]string {
	t.Helper()
	text := string(raw)
	if !strings.HasPrefix(text, csvBOM) {
		t.Fatalf("CSV missing UTF-8 BOM, starts with %q", text[:min(8, len(text))])
	}
	reader := csv.NewReader(strings.NewReader(strings.TrimPrefix(text, csvBOM)))
	records, err := reader.ReadAll()
	if err != nil {
		t.Fatalf("parse CSV: %v", err)
	}
	return records
}

func TestCSVHeaderIs18Columns(t *testing.T) {
	if len(CSVHeader) != 18 {
		t.Fatalf("CSVHeader has %d columns, want 18", len(CSVHeader))
	}
	records := decodeCSV(t, RenderCSV(nil))
	if len(records) != 1 {
		t.Fatalf("records = %d, want header only", len(records))
	}
	if strings.Join(records[0], ",") != strings.Join(CSVHeader, ",") {
		t.Errorf("header = %v, want %v", records[0], CSVHeader)
	}
}

func TestCSVRendersAllColumns(t *testing.T) {
	created := time.Date(2026, 12, 17, 8, 30, 0, 0, time.UTC)
	item := Submission{
		ID:          "11111111-1111-4111-8111-111111111111",
		Source:      "form",
		Company:     "ACME 制造",
		Industry:    "制造业",
		ContactName: "张三",
		Contact:     "wx: zhangsan",
		Payload:     []byte(`{"company":"ACME 制造","openA":"诊断摘要正文","openB":"page=contact-v3;qs=12","scale":"200 人","topics":["AI 客服","数据分析"],"profileCompany":"ACME","profileRole":"CTO","profileIndustry":"制造业"}`),
		Status:      StatusReached,
		CreatedAt:   created,
		UpdatedAt:   created.Add(time.Hour),
	}
	records := decodeCSV(t, RenderCSV([]Submission{item}))
	if len(records) != 2 {
		t.Fatalf("records = %d, want header + 1", len(records))
	}
	row := records[1]
	if len(row) != 18 {
		t.Fatalf("row has %d columns, want 18", len(row))
	}
	want := map[int]string{
		0:  item.ID,
		1:  "2026-12-17 08:30:00",
		2:  "reached",
		3:  "ACME 制造",
		4:  "制造业",
		5:  "张三",
		6:  "wx: zhangsan",
		7:  "",
		8:  "",
		9:  "",
		10: "",
		11: "200 人",
		12: "AI 客服; 数据分析",
		13: "诊断摘要正文",
		14: "page=contact-v3;qs=12",
		15: "ACME",
		16: "CTO",
		17: "制造业",
	}
	for i, expected := range want {
		if row[i] != expected {
			t.Errorf("column %d = %q, want %q", i, row[i], expected)
		}
	}
}

func TestCSVNeutralizesFormulaPrefixes(t *testing.T) {
	cases := []struct {
		name  string
		value string
		want  string
	}{
		{"equals", "=cmd|' /C calc'!A0", "'=cmd|' /C calc'!A0"},
		{"plus", "+1+1", "'+1+1"},
		{"minus", "-1+1", "'-1+1"},
		{"at", "@SUM(A1)", "'@SUM(A1)"},
		{"leading space then formula", "   =1+1", "'   =1+1"},
		{"leading tab then formula", "\t=1+1", "'\t=1+1"},
		{"leading BOM then formula", "\ufeff=1+1", "'\ufeff=1+1"},
		{"plain text untouched", "ACME", "ACME"},
		{"internal equals untouched", "a=b", "a=b"},
		{"negative number is neutralized", "-5", "'-5"},
	}
	for _, tc := range cases {
		item := Submission{ID: tc.name, Company: tc.value, CreatedAt: time.Unix(0, 0)}
		records := decodeCSV(t, RenderCSV([]Submission{item}))
		if got := records[1][3]; got != tc.want {
			t.Errorf("%s: company cell = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestCSVQuotesCRLFAndCommas(t *testing.T) {
	item := Submission{
		ID:        "1",
		Company:   `ACME, "北美"`,
		Contact:   "line1\r\nline2",
		Payload:   []byte(`{"openA":"第一行\n第二行"}`),
		Status:    StatusNew,
		CreatedAt: time.Unix(0, 0),
	}
	records := decodeCSV(t, RenderCSV([]Submission{item}))
	if len(records) != 2 {
		t.Fatalf("records = %d, want 2 (CR/LF must stay inside one cell)", len(records))
	}
	if records[1][3] != `ACME, "北美"` {
		t.Errorf("company round-trip = %q", records[1][4])
	}
	// encoding/csv normalizes CRLF to LF on read; what matters is that the
	// newline stayed inside one quoted cell instead of splitting the row.
	if records[1][6] != "line1\nline2" {
		t.Errorf("contact CRLF round-trip = %q", records[1][6])
	}
	if records[1][13] != "第一行\n第二行" {
		t.Errorf("openA newline round-trip = %q", records[1][13])
	}
}

func TestCSVLegacyColumnsAndPayloadCells(t *testing.T) {
	item := Submission{
		ID:        "1",
		Source:    "form",
		Industry:  "个人联系",
		Company:   "小明",
		Payload:   []byte(`{"openA":"你好","openB":"page=contact-personal;t=1","depts":[{"name":"财务部","headcount":3}],"painPoints":[{"task":"核算","freq":"每周","hours":"3"}],"humanReview":"人审","expectation":"期望"}`),
		Status:    StatusNew,
		CreatedAt: time.Unix(0, 0),
	}
	records := decodeCSV(t, RenderCSV([]Submission{item}))
	if records[1][2] != "new" {
		t.Errorf("status = %q, want raw new", records[1][2])
	}
	if records[1][13] != "你好" {
		t.Errorf("openA = %q", records[1][13])
	}
	if records[1][7] != "财务部(3)" || records[1][8] != "核算/每周/3h/周" {
		t.Errorf("depts/pains = %q / %q", records[1][7], records[1][8])
	}
	if records[1][9] != "人审" || records[1][10] != "期望" {
		t.Errorf("humanReview/expectation = %q / %q", records[1][9], records[1][10])
	}
}
