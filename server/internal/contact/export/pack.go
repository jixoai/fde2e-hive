package export

import (
	"encoding/json"
	"image/color"
	"strconv"
	"strings"
	"time"
)

// Submission is the database row surface the export package consumes. It is a
// plain struct (not the contact package type) so contact can import export for
// its mail templates without an import cycle.
type Submission struct {
	ID          string
	Source      string
	Company     string
	Industry    string
	ContactName string
	Contact     string
	Payload     []byte
	Status      string
	CreatedAt   time.Time
}

// payloadFields mirrors the canonical contact payload keys. Historical keys
// (departments, freeChat) are read as fallbacks so old leads still render.
type payloadFields struct {
	Scale           string           `json:"scale"`
	Topics          []string         `json:"topics"`
	OpenA           string           `json:"openA"`
	FreeChat        string           `json:"freeChat"`
	OpenB           string           `json:"openB"`
	ProfileCompany  string           `json:"profileCompany"`
	ProfileRole     string           `json:"profileRole"`
	ProfileIndustry string           `json:"profileIndustry"`
	Depts           []map[string]any `json:"depts"`
	Departments     []map[string]any `json:"departments"`
	PainPoints      []map[string]any `json:"painPoints"`
	HumanReview     any              `json:"humanReview"`
	Expectation     any              `json:"expectation"`
	Mode            string           `json:"mode"`
}

func textOf(value any) string {
	switch v := value.(type) {
	case nil:
		return ""
	case string:
		return strings.TrimSpace(v)
	case float64:
		if v == float64(int64(v)) {
			return strconv.FormatInt(int64(v), 10)
		}
		return strconv.FormatFloat(v, 'f', -1, 64)
	case bool:
		if v {
			return "true"
		}
		return "false"
	default:
		return ""
	}
}

// IsPersonal mirrors contact.IsPersonal: industry marker or openB page token.
func IsPersonal(industry, openB string) bool {
	if strings.TrimSpace(industry) == "个人联系" {
		return true
	}
	for _, part := range strings.Split(openB, ";") {
		if strings.TrimSpace(part) == "page=contact-personal" {
			return true
		}
	}
	return false
}

// LeadFromSubmission derives the unified view model from one stored row.
// Malformed payload JSON degrades to empty fields instead of failing the export.
func LeadFromSubmission(item Submission) Lead {
	var p payloadFields
	if len(item.Payload) > 0 {
		_ = json.Unmarshal(item.Payload, &p)
	}
	personal := IsPersonal(item.Industry, p.OpenB) || strings.TrimSpace(p.Mode) == "personal"
	lead := Lead{
		ID:              item.ID,
		Source:          defaultString(item.Source, "form"),
		Kind:            KindCompany,
		Status:          defaultString(item.Status, "new"),
		CreatedAt:       item.CreatedAt,
		Company:         strings.TrimSpace(item.Company),
		Industry:        strings.TrimSpace(item.Industry),
		ContactName:     strings.TrimSpace(item.ContactName),
		Contact:         strings.TrimSpace(item.Contact),
		Scale:           strings.TrimSpace(p.Scale),
		OpenB:           strings.TrimSpace(p.OpenB),
		Message:         firstNonEmpty(strings.TrimSpace(p.OpenA), strings.TrimSpace(p.FreeChat)),
		ProfileCompany:  strings.TrimSpace(p.ProfileCompany),
		ProfileRole:     strings.TrimSpace(p.ProfileRole),
		ProfileIndustry: strings.TrimSpace(p.ProfileIndustry),
		HumanReview:     textOf(p.HumanReview),
		Expectation:     textOf(p.Expectation),
	}
	if personal {
		lead.Kind = KindPersonal
	}
	lead.Topics = cleanTopics(p.Topics)
	rows := p.Depts
	if len(rows) == 0 {
		rows = p.Departments
	}
	for _, row := range rows {
		name := textOf(row["name"])
		if name == "" {
			continue
		}
		lead.Depts = append(lead.Depts, Dept{Name: name, Headcount: textOf(row["headcount"])})
	}
	for _, row := range p.PainPoints {
		task := textOf(row["task"])
		if task == "" {
			continue
		}
		lead.Pains = append(lead.Pains, Pain{
			Task:  task,
			Freq:  textOf(row["freq"]),
			Hours: textOf(row["hours"]),
			Note:  textOf(row["note"]),
		})
	}
	lead.Name = lead.Company
	if lead.Name == "" {
		lead.Name = lead.ContactName
	}
	if lead.Name == "" {
		if personal {
			lead.Name = "未留昵称"
		} else {
			lead.Name = "未留公司名"
		}
	}
	return lead
}

// LeadsFromSubmissions converts rows in order.
func LeadsFromSubmissions(items []Submission) []Lead {
	leads := make([]Lead, 0, len(items))
	for _, item := range items {
		leads = append(leads, LeadFromSubmission(item))
	}
	return leads
}

func cleanTopics(raw []string) []string {
	out := make([]string, 0, len(raw))
	for _, topic := range raw {
		topic = strings.TrimSpace(topic)
		if topic != "" {
			out = append(out, topic)
		}
	}
	return out
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

func defaultString(value, fallback string) string {
	if strings.TrimSpace(value) == "" {
		return fallback
	}
	return strings.TrimSpace(value)
}

// TonePalette is one semantic status color triple.
type TonePalette struct {
	Fg   RGB
	Bg   RGB
	Line RGB
}

// RGB is a format-neutral 8-bit color.
type RGB struct{ R, G, B uint8 }

// TonePalette returns the solid-glass semantic colors for a status tone.
func (t Theme) TonePalette(tone Tone) TonePalette {
	switch tone {
	case ToneSuccess:
		return TonePalette{Fg: fromRGBA(t.Success), Bg: fromRGBA(t.SuccessSoft), Line: fromRGBA(t.SuccessLine)}
	case ToneWarning:
		return TonePalette{Fg: fromRGBA(t.Warning), Bg: fromRGBA(t.WarningSoft), Line: fromRGBA(t.WarningLine)}
	case ToneInfo:
		return TonePalette{Fg: fromRGBA(t.Info), Bg: fromRGBA(t.InfoSoft), Line: fromRGBA(t.InfoLine)}
	case ToneDanger:
		return TonePalette{Fg: fromRGBA(t.Danger), Bg: fromRGBA(t.NeutralSoft), Line: fromRGBA(t.NeutralLine)}
	default:
		return TonePalette{Fg: fromRGBA(t.Neutral), Bg: fromRGBA(t.NeutralSoft), Line: fromRGBA(t.NeutralLine)}
	}
}

func fromRGBA(c color.RGBA) RGB { return RGB{c.R, c.G, c.B} }

// Hex returns "#rrggbb".
func (c RGB) Hex() string {
	const digits = "0123456789abcdef"
	buf := [7]byte{'#'}
	for i, v := range [3]uint8{c.R, c.G, c.B} {
		buf[1+i*2] = digits[v>>4]
		buf[2+i*2] = digits[v&0x0f]
	}
	return string(buf[:])
}
