package contact

import (
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"
)

// Public form bounds (design §3: "校验 at-least-one + company/contact ≤200 +
// payload 白名单/截断（profile≤100）").
const (
	maxCompanyRunes     = 200
	maxContactRunes     = 200
	maxContactNameRunes = 100
	maxIndustryRunes    = 100
	maxScaleRunes       = 100
	maxTopicRunes       = 60
	maxTopics           = 16
	maxOpenARunes       = 2000
	maxOpenBRunes       = 500
	maxProfileRunes     = 100
)

// personalIndustryMarker is the legacy personal-lead marker in `industry`.
const personalIndustryMarker = "个人联系"

// SubmitInput is the public form payload. It is exactly the 8 base keys plus
// the 3 optional profile keys; unknown JSON keys never reach the database.
type SubmitInput struct {
	Company         string   `json:"company,omitempty"`
	Industry        string   `json:"industry,omitempty"`
	Contact         string   `json:"contact,omitempty"`
	ContactName     string   `json:"contactName,omitempty"`
	Scale           string   `json:"scale,omitempty"`
	Topics          []string `json:"topics,omitempty"`
	OpenA           string   `json:"openA,omitempty"`
	OpenB           string   `json:"openB,omitempty"`
	ProfileCompany  string   `json:"profileCompany,omitempty"`
	ProfileRole     string   `json:"profileRole,omitempty"`
	ProfileIndustry string   `json:"profileIndustry,omitempty"`
}

// Normalized is a validated, truncated submission ready for persistence.
type Normalized struct {
	Company         string
	Industry        string
	Contact         string
	ContactName     string
	Scale           string
	Topics          []string
	OpenA           string
	OpenB           string
	ProfileCompany  string
	ProfileRole     string
	ProfileIndustry string
	Personal        bool
}

// FieldDetail mirrors apierr.Detail without importing the HTTP layer.
type FieldDetail struct {
	Message  string
	Location string
}

// ValidationError is a field-level form rejection (HTTP 422).
type ValidationError struct {
	Message  string
	Details  []FieldDetail
	Personal bool
}

func (e *ValidationError) Error() string { return "contact: " + e.Message }

func validationError(message string, details ...FieldDetail) *ValidationError {
	return &ValidationError{Message: message, Details: details}
}

// IsPersonal reports the personal-lead marker: `industry=个人联系`, or an
// `openB` query-like string containing the `page=contact-personal` token.
func IsPersonal(industry, openB string) bool {
	if strings.TrimSpace(industry) == personalIndustryMarker {
		return true
	}
	for _, part := range strings.Split(openB, ";") {
		if strings.TrimSpace(part) == "page=contact-personal" {
			return true
		}
	}
	return false
}

// Normalize validates the public submission and truncates the free-form
// payload keys. It is exported so the HTTP layer can answer 422 before the
// (possibly disabled) service is consulted.
func Normalize(in SubmitInput) (Normalized, *ValidationError) {
	company := cleanText(in.Company)
	contact := cleanText(in.Contact)
	if utf8.RuneCountInString(company) > maxCompanyRunes {
		return Normalized{}, validationError("公司名称过长", FieldDetail{
			Message: fmt.Sprintf("公司名称最多 %d 个字符", maxCompanyRunes), Location: "body.company",
		})
	}
	if utf8.RuneCountInString(contact) > maxContactRunes {
		return Normalized{}, validationError("联系方式过长", FieldDetail{
			Message: fmt.Sprintf("联系方式最多 %d 个字符", maxContactRunes), Location: "body.contact",
		})
	}

	openA := clipRunes(cleanText(in.OpenA), maxOpenARunes)
	openB := clipRunes(cleanText(in.OpenB), maxOpenBRunes)
	industry := clipRunes(cleanText(in.Industry), maxIndustryRunes)
	topics := cleanTopics(in.Topics)

	// At least one field must carry content. `openB` counts: it is a real
	// field of the historical contract even though it is metadata-only.
	if company == "" && industry == "" && contact == "" && cleanText(in.ContactName) == "" &&
		cleanText(in.Scale) == "" && len(topics) == 0 && openA == "" && openB == "" {
		return Normalized{}, validationError("表单内容为空", FieldDetail{
			Message: "至少填写一个字段", Location: "body",
		})
	}

	personal := IsPersonal(industry, openB)
	norm := Normalized{
		Company:         company,
		Industry:        industry,
		Contact:         contact,
		ContactName:     clipRunes(cleanText(in.ContactName), maxContactNameRunes),
		Scale:           clipRunes(cleanText(in.Scale), maxScaleRunes),
		Topics:          topics,
		OpenA:           openA,
		OpenB:           openB,
		ProfileCompany:  clipRunes(cleanText(in.ProfileCompany), maxProfileRunes),
		ProfileRole:     clipRunes(cleanText(in.ProfileRole), maxProfileRunes),
		ProfileIndustry: clipRunes(cleanText(in.ProfileIndustry), maxProfileRunes),
		Personal:        personal,
	}
	if personal {
		var missing []FieldDetail
		if norm.Company == "" {
			missing = append(missing, FieldDetail{Message: "个人联系必须填写昵称/公司", Location: "body.company"})
		}
		if norm.Contact == "" {
			missing = append(missing, FieldDetail{Message: "个人联系必须填写联系方式", Location: "body.contact"})
		}
		if norm.OpenA == "" {
			missing = append(missing, FieldDetail{Message: "个人联系必须填写留言", Location: "body.openA"})
		}
		if len(missing) > 0 {
			return Normalized{}, &ValidationError{
				Message:  "个人联系信息不完整",
				Details:  missing,
				Personal: true,
			}
		}
	}
	return norm, nil
}

// Payload renders the stored jsonb object. Every key is always present so the
// console can read payload.openA etc. without null checks.
func (n Normalized) Payload() ([]byte, error) {
	topics := n.Topics
	if topics == nil {
		topics = []string{}
	}
	return json.Marshal(struct {
		Company         string   `json:"company"`
		Industry        string   `json:"industry"`
		Contact         string   `json:"contact"`
		ContactName     string   `json:"contactName"`
		Scale           string   `json:"scale"`
		Topics          []string `json:"topics"`
		OpenA           string   `json:"openA"`
		OpenB           string   `json:"openB"`
		ProfileCompany  string   `json:"profileCompany"`
		ProfileRole     string   `json:"profileRole"`
		ProfileIndustry string   `json:"profileIndustry"`
	}{
		Company: n.Company, Industry: n.Industry, Contact: n.Contact,
		ContactName: n.ContactName, Scale: n.Scale, Topics: topics,
		OpenA: n.OpenA, OpenB: n.OpenB,
		ProfileCompany: n.ProfileCompany, ProfileRole: n.ProfileRole, ProfileIndustry: n.ProfileIndustry,
	})
}

// cleanText drops NUL bytes (PostgreSQL text rejects them) and trims edges.
func cleanText(raw string) string {
	return strings.TrimSpace(strings.ReplaceAll(raw, "\x00", ""))
}

// clipRunes truncates by rune count without splitting a surrogate pair.
func clipRunes(raw string, max int) string {
	runes := []rune(raw)
	if len(runes) <= max {
		return raw
	}
	return string(runes[:max])
}

// cleanTopics trims, drops empties, dedupes (case-sensitive) and caps the list.
func cleanTopics(raw []string) []string {
	out := make([]string, 0, len(raw))
	seen := make(map[string]struct{}, len(raw))
	for _, topic := range raw {
		topic = clipRunes(cleanText(topic), maxTopicRunes)
		if topic == "" {
			continue
		}
		if _, ok := seen[topic]; ok {
			continue
		}
		seen[topic] = struct{}{}
		out = append(out, topic)
		if len(out) >= maxTopics {
			break
		}
	}
	return out
}
