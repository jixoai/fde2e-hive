package export

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

// Lead is the format-neutral view model shared by every exported document and
// the notification mail. It carries only display-ready strings so each renderer
// (xlsx / html / pdf / png / mail) stays independent from the database shape.
type Lead struct {
	ID        string
	Source    string // form | email | other
	Kind      string // personal | company
	Status    string // new | reached | won | archived
	CreatedAt time.Time

	Name        string // display title: company, else contact name, else placeholder
	Company     string
	Industry    string
	ContactName string
	Contact     string
	Scale       string
	OpenB       string
	Topics      []string
	Message     string // openA / freeChat (留言 or 诊断摘要)

	ProfileCompany  string
	ProfileRole     string
	ProfileIndustry string

	Depts       []Dept
	Pains       []Pain
	HumanReview string
	Expectation string
}

// Dept is one department row of an enterprise lead.
type Dept struct {
	Name      string
	Headcount string // raw value; "0" and "" mean unspecified
}

// Pain is one pain-point row of an enterprise lead.
type Pain struct {
	Task  string
	Freq  string
	Hours string
	Note  string
}

// HasHeadcount reports whether a department headcount is a real number rather
// than the legacy "0 = unspecified" placeholder.
func (d Dept) HasHeadcount() bool {
	return d.Headcount != "" && d.Headcount != "0"
}

// Summary is the document-level overview shown at the top of every export.
type Summary struct {
	Total    int
	Personal int
	Company  int
	ByStatus map[string]int
}

// Summarize counts leads once so every format shows identical numbers.
func Summarize(leads []Lead) Summary {
	s := Summary{Total: len(leads), ByStatus: map[string]int{}}
	for _, lead := range leads {
		if lead.Kind == KindPersonal {
			s.Personal++
		} else {
			s.Company++
		}
		s.ByStatus[lead.Status]++
	}
	return s
}

// Filter describes the active export filter for display in the document header.
type Filter struct {
	Status string
	Type   string
	Query  string
	IDs    int // number of explicitly selected leads (0 = not an ID export)
}

// Describe renders the filter as a short human sentence ("全部线索" when unfiltered).
func (f Filter) Describe() string {
	parts := make([]string, 0, 3)
	if f.Type == "personal" {
		parts = append(parts, "类型：个人")
	} else if f.Type == "company" {
		parts = append(parts, "类型：企业")
	}
	if f.Status != "" {
		parts = append(parts, "状态："+StatusLabel(f.Status))
	}
	if q := strings.TrimSpace(f.Query); q != "" {
		parts = append(parts, "关键词："+q)
	}
	if f.IDs > 0 {
		parts = append(parts, fmt.Sprintf("已选 %d 条", f.IDs))
	}
	if len(parts) == 0 {
		return "全部线索"
	}
	return strings.Join(parts, " · ")
}

// StatusOrder is the fixed display order of statuses in summaries and legends.
var StatusOrder = []string{"new", "reached", "won", "archived"}

// StatusLabel maps a stored status to the console wording (matches the web
// CONTACT_STATUS_META single source).
func StatusLabel(status string) string {
	switch status {
	case "new":
		return "未处理"
	case "reached":
		return "已跟进"
	case "won":
		return "已成交"
	case "archived":
		return "已归档"
	default:
		if status == "" {
			return "未处理"
		}
		return status
	}
}

// KindLabel maps the lead kind to its Chinese badge.
func KindLabel(kind string) string {
	if kind == KindPersonal {
		return "个人"
	}
	return "企业"
}

// SourceLabel maps the submission source.
func SourceLabel(source string) string {
	switch source {
	case "email":
		return "邮件来信"
	case "form":
		return "官网表单"
	default:
		if source == "" {
			return "官网表单"
		}
		return source
	}
}

// PageSourceLabel turns the stored openB tracking token into the page a lead
// came from. Legacy rows carry a query-like string such as
// "page=contact-personal;mode=personal;t=179..."; the XLSX and mail bodies
// show the human label, while CSV keeps the raw value for contract stability.
func PageSourceLabel(openB string) string {
	openB = strings.TrimSpace(openB)
	if openB == "" {
		return "—"
	}
	page, qs := "", ""
	for _, part := range strings.Split(openB, ";") {
		key, value, ok := strings.Cut(strings.TrimSpace(part), "=")
		if !ok {
			continue
		}
		switch strings.TrimSpace(key) {
		case "page":
			page = strings.TrimSpace(value)
		case "qs":
			qs = strings.TrimSpace(value)
		}
	}
	label := ""
	switch page {
	case "contact-personal":
		label = "联系页 · 个人版"
	case "contact-v3":
		label = "联系页 v3"
	case "contact":
		label = "联系页"
	case "":
		// No page token: keep whatever the source recorded rather than
		// inventing a destination.
		return openB
	default:
		label = page
	}
	if qs != "" {
		label += " · " + qs + " 问"
	}
	return label
}

// Tone is the semantic status tone shared by all renderers.
type Tone string

const (
	ToneNeutral Tone = "neutral"
	ToneSuccess Tone = "success"
	ToneWarning Tone = "warning"
	ToneInfo    Tone = "info"
	ToneDanger  Tone = "danger"
)

// Kind constants.
const (
	KindPersonal = "personal"
	KindCompany  = "company"
)

// StatusTone maps a status to its semantic tone (mirrors CONTACT_STATUS_META).
func StatusTone(status string) Tone {
	switch status {
	case "new":
		return ToneWarning
	case "reached":
		return ToneInfo
	case "won":
		return ToneSuccess
	case "archived":
		return ToneNeutral
	default:
		return ToneNeutral
	}
}

// ProfileEntries returns the filled personal-profile pairs in fixed order.
func (l Lead) ProfileEntries() [][2]string {
	out := make([][2]string, 0, 3)
	for _, kv := range [][2]string{
		{"公司", l.ProfileCompany},
		{"职务", l.ProfileRole},
		{"行业", l.ProfileIndustry},
	} {
		if strings.TrimSpace(kv[1]) != "" {
			out = append(out, kv)
		}
	}
	return out
}

// SortedStatuses returns the statuses that occur in the summary, in fixed order.
func (s Summary) SortedStatuses() []string {
	out := make([]string, 0, len(s.ByStatus))
	for _, status := range StatusOrder {
		if s.ByStatus[status] > 0 {
			out = append(out, status)
		}
	}
	return out
}

// GeneratedAt formats the export timestamp in China Standard Time for headers
// (the service operates in UTC+8; documents are for people, not machines).
func GeneratedAt(t time.Time) string {
	if t.IsZero() {
		t = time.Now()
	}
	return t.In(time.FixedZone("CST", 8*3600)).Format("2006-01-02 15:04")
}

// FormatTime renders a lead timestamp for documents, timezone-stable.
func FormatTime(t time.Time) string {
	if t.IsZero() {
		return "—"
	}
	return t.In(time.FixedZone("CST", 8*3600)).Format("2006-01-02 15:04")
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
