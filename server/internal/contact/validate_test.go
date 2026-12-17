package contact

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestNormalizeEmptyForm(t *testing.T) {
	if _, err := Normalize(SubmitInput{}); err == nil {
		t.Fatal("empty payload accepted")
	} else if err.Personal {
		t.Errorf("empty payload marked personal")
	}
}

func TestNormalizeTruncatesFreeFormFields(t *testing.T) {
	long := strings.Repeat("工", 150)
	norm, err := Normalize(SubmitInput{
		Company:         "ACME",
		Industry:        long,
		ContactName:     strings.Repeat("名", 150),
		Scale:           strings.Repeat("规", 150),
		Topics:          []string{"a", "a", "", strings.Repeat("题", 80)},
		OpenA:           strings.Repeat("留", 2500),
		OpenB:           strings.Repeat("b", 600),
		ProfileCompany:  strings.Repeat("画", 150),
		ProfileRole:     strings.Repeat("职", 150),
		ProfileIndustry: strings.Repeat("行", 150),
	})
	if err != nil {
		t.Fatalf("Normalize: %v", err)
	}
	if n := len([]rune(norm.Industry)); n != maxIndustryRunes {
		t.Errorf("industry runes = %d, want %d", n, maxIndustryRunes)
	}
	if n := len([]rune(norm.ContactName)); n != maxContactNameRunes {
		t.Errorf("contactName runes = %d, want %d", n, maxContactNameRunes)
	}
	if n := len([]rune(norm.Scale)); n != maxScaleRunes {
		t.Errorf("scale runes = %d, want %d", n, maxScaleRunes)
	}
	if n := len([]rune(norm.OpenA)); n != maxOpenARunes {
		t.Errorf("openA runes = %d, want %d", n, maxOpenARunes)
	}
	if n := len([]rune(norm.OpenB)); n != maxOpenBRunes {
		t.Errorf("openB runes = %d, want %d", n, maxOpenBRunes)
	}
	for name, got := range map[string]string{
		"profileCompany": norm.ProfileCompany, "profileRole": norm.ProfileRole,
		"profileIndustry": norm.ProfileIndustry,
	} {
		if n := len([]rune(got)); n != maxProfileRunes {
			t.Errorf("%s runes = %d, want %d", name, n, maxProfileRunes)
		}
	}
	if len(norm.Topics) != 2 {
		t.Fatalf("topics = %v, want dedupe/empty-drop to 2", norm.Topics)
	}
	if n := len([]rune(norm.Topics[1])); n != maxTopicRunes {
		t.Errorf("topic runes = %d, want %d", n, maxTopicRunes)
	}
}

func TestNormalizeRejectsOversizedCompanyContact(t *testing.T) {
	tooLong := strings.Repeat("x", maxCompanyRunes+1)
	if _, err := Normalize(SubmitInput{Company: tooLong}); err == nil {
		t.Error("oversized company accepted")
	}
	if _, err := Normalize(SubmitInput{Contact: tooLong}); err == nil {
		t.Error("oversized contact accepted")
	}
}

func TestNormalizeStripsNUL(t *testing.T) {
	norm, err := Normalize(SubmitInput{Company: "A\x00CME", ContactName: "张\x00三"})
	if err != nil {
		t.Fatalf("Normalize: %v", err)
	}
	if norm.Company != "ACME" || norm.ContactName != "张三" {
		t.Errorf("NUL not stripped: %#v", norm)
	}
}

func TestIsPersonalMarkers(t *testing.T) {
	cases := []struct {
		name     string
		industry string
		openB    string
		want     bool
	}{
		{"industry marker", "个人联系", "", true},
		{"industry marker spaced", " 个人联系 ", "", true},
		{"openB single token", "", "page=contact-personal", true},
		{"openB first token", "", "page=contact-personal;mode=personal;t=1", true},
		{"openB middle token", "", "a=1; page=contact-personal ;b=2", true},
		{"lookalike prefix", "", "page=contact-personal-x", false},
		{"lookalike suffix", "", "xpage=contact-personal", false},
		{"enterprise", "制造业", "page=contact-v3;qs=12", false},
	}
	for _, tc := range cases {
		if got := IsPersonal(tc.industry, tc.openB); got != tc.want {
			t.Errorf("%s: IsPersonal(%q, %q) = %v, want %v", tc.name, tc.industry, tc.openB, got, tc.want)
		}
	}
}

func TestNormalizePersonalRequiresCompanyContactAndMessage(t *testing.T) {
	cases := []struct {
		name   string
		input  SubmitInput
		fields []string
	}{
		{
			name:   "missing all",
			input:  SubmitInput{Industry: "个人联系"},
			fields: []string{"body.company", "body.contact", "body.openA"},
		},
		{
			name:   "missing message",
			input:  SubmitInput{Industry: "个人联系", Company: "小明", Contact: "wx: xm"},
			fields: []string{"body.openA"},
		},
		{
			name:   "missing contact",
			input:  SubmitInput{OpenB: "page=contact-personal;t=1", Company: "小明", OpenA: "你好"},
			fields: []string{"body.contact"},
		},
		{
			name:   "missing company",
			input:  SubmitInput{Industry: "个人联系", Contact: "wx: xm", OpenA: "你好"},
			fields: []string{"body.company"},
		},
	}
	for _, tc := range cases {
		_, err := Normalize(tc.input)
		if err == nil {
			t.Fatalf("%s: incomplete personal accepted", tc.name)
		}
		if !err.Personal {
			t.Errorf("%s: error not marked personal", tc.name)
		}
		if len(err.Details) != len(tc.fields) {
			t.Fatalf("%s: details = %+v, want %d", tc.name, err.Details, len(tc.fields))
		}
		for i, field := range tc.fields {
			if err.Details[i].Location != field {
				t.Errorf("%s: detail[%d] = %s, want %s", tc.name, i, err.Details[i].Location, field)
			}
		}
	}

	valid := SubmitInput{Industry: "个人联系", Company: "小明", Contact: "wx: xm", OpenA: "你好"}
	norm, err := Normalize(valid)
	if err != nil {
		t.Fatalf("complete personal rejected: %v", err)
	}
	if !norm.Personal {
		t.Error("personal flag dropped")
	}
}

func TestPayloadShapeIsWhitelisted(t *testing.T) {
	norm, err := Normalize(SubmitInput{Company: "ACME", Topics: []string{"AI"}})
	if err != nil {
		t.Fatalf("Normalize: %v", err)
	}
	raw, payloadErr := norm.Payload()
	if payloadErr != nil {
		t.Fatalf("Payload: %v", payloadErr)
	}
	var payload map[string]any
	if err := json.Unmarshal(raw, &payload); err != nil {
		t.Fatalf("decode payload: %v", err)
	}
	wantKeys := []string{
		"company", "industry", "contact", "contactName", "scale", "topics",
		"openA", "openB", "profileCompany", "profileRole", "profileIndustry",
	}
	if len(payload) != len(wantKeys) {
		t.Fatalf("payload keys = %d, want %d: %s", len(payload), len(wantKeys), raw)
	}
	for _, key := range wantKeys {
		if _, ok := payload[key]; !ok {
			t.Errorf("payload missing %q", key)
		}
	}
	topics, ok := payload["topics"].([]any)
	if !ok || len(topics) != 1 || topics[0] != "AI" {
		t.Errorf("payload topics = %v", payload["topics"])
	}
}

func TestNormalizeSubscriptionEmail(t *testing.T) {
	cases := []struct {
		raw  string
		want string
		ok   bool
	}{
		{" Ops@Example.COM ", "ops@example.com", true},
		{"a.b+c@sub.example.com", "a.b+c@sub.example.com", true},
		{"", "", false},
		{"no-at-sign", "", false},
		{"a@b", "", false},
		{"a b@example.com", "", false},
		{"a@example..com", "", false},
		{"a..b@example.com", "", false},
	}
	for _, tc := range cases {
		got, err := NormalizeSubscriptionEmail(tc.raw)
		if tc.ok {
			if err != nil || got != tc.want {
				t.Errorf("NormalizeSubscriptionEmail(%q) = (%q, %v), want (%q, nil)", tc.raw, got, err, tc.want)
			}
			continue
		}
		if !errors.Is(err, ErrInvalidEmail) {
			t.Errorf("NormalizeSubscriptionEmail(%q) error = %v, want ErrInvalidEmail", tc.raw, err)
		}
	}
}
