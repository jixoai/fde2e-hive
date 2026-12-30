package sms

import (
	"strings"
	"testing"
)

func TestConvertTemplateContentDialect(t *testing.T) {
	cases := []struct {
		name     string
		content  string
		signName string
		want     string
	}{
		{
			name:     "strip matching leading prefix",
			content:  "【FDE2E】您的验证码是{{code}}，5分钟内有效。",
			signName: "FDE2E",
			want:     "您的验证码是${code}，5分钟内有效。",
		},
		{
			name:     "strip prefix with surrounding whitespace",
			content:  "  【FDE2E】  您的验证码是{{code}}  ",
			signName: "FDE2E",
			want:     "您的验证码是${code}",
		},
		{
			name:     "different sign keeps prefix in content",
			content:  "【Hive】您的验证码是{{code}}",
			signName: "FDE2E",
			want:     "【Hive】您的验证码是${code}",
		},
		{
			name:     "prefix in the middle is not stripped",
			content:  "您好【FDE2E】{{name}}",
			signName: "FDE2E",
			want:     "您好【FDE2E】${name}",
		},
		{
			name:     "no variables",
			content:  "【FDE2E】系统维护通知",
			signName: "FDE2E",
			want:     "系统维护通知",
		},
		{
			name:     "empty sign name leaves prefix",
			content:  "【FDE2E】您好{{name}}",
			signName: "",
			want:     "【FDE2E】您好${name}",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ConvertTemplateContent(tc.content, tc.signName); got != tc.want {
				t.Fatalf("ConvertTemplateContent(%q, %q) = %q, want %q", tc.content, tc.signName, got, tc.want)
			}
		})
	}
}

func TestProviderTemplateTypeMapping(t *testing.T) {
	cases := map[string]int{
		CategoryOTP:          TemplateTypeOTP,
		CategoryNotification: TemplateTypeNotification,
		CategoryMarketing:    TemplateTypeMarketing,
	}
	for category, want := range cases {
		got, verr := ProviderTemplateType(category)
		if verr != nil || got != want {
			t.Errorf("ProviderTemplateType(%q) = %d, %v; want %d", category, got, verr, want)
		}
	}
	if _, verr := ProviderTemplateType("bogus"); verr == nil {
		t.Error("bogus category accepted")
	}
}

func TestDefaultTemplateRule(t *testing.T) {
	cases := []struct {
		name      string
		category  string
		variables []string
		want      string
	}{
		{"otp single code", CategoryOTP, []string{"code"}, `{"code":"numberCaptcha"}`},
		{"otp single non-code", CategoryOTP, []string{"pin"}, `{"pin":"numberCaptcha"}`},
		{"otp code plus other", CategoryOTP, []string{"code", "expire"}, `{"code":"numberCaptcha","expire":"others"}`},
		{"otp multi no code", CategoryOTP, []string{"a", "b"}, `{"a":"others","b":"others"}`},
		{"notification", CategoryNotification, []string{"name"}, `{"name":"others"}`},
		{"marketing", CategoryMarketing, []string{"code", "name"}, `{"code":"others","name":"others"}`},
		{"no variables", CategoryOTP, nil, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := DefaultTemplateRule(tc.category, tc.variables); got != tc.want {
				t.Fatalf("DefaultTemplateRule = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestParseTemplateRuleValidation(t *testing.T) {
	variables := []string{"code", "expire"}
	valid, verr := ParseTemplateRule(`{"code":"numberCaptcha","expire":"others"}`, variables)
	if verr != nil {
		t.Fatalf("valid rule rejected: %v", verr)
	}
	if valid != `{"code":"numberCaptcha","expire":"others"}` {
		t.Fatalf("canonical rule = %q", valid)
	}
	invalid := []struct {
		name string
		raw  string
		vars []string
	}{
		{"not json", "code=1", variables},
		{"json array", `["code"]`, variables},
		{"json null", `null`, variables},
		{"missing key", `{"code":"numberCaptcha"}`, variables},
		{"extra key", `{"code":"numberCaptcha","expire":"others","x":"others"}`, variables},
		{"non-string value", `{"code":1,"expire":"others"}`, variables},
		{"blank value", `{"code":"","expire":"others"}`, variables},
		{"non-identifier value", `{"code":"number captcha","expire":"others"}`, variables},
	}
	for _, tc := range invalid {
		t.Run(tc.name, func(t *testing.T) {
			if _, verr := ParseTemplateRule(tc.raw, tc.vars); verr == nil {
				t.Fatalf("invalid rule accepted: %s", tc.raw)
			}
		})
	}
}

func TestBuildProviderDialect(t *testing.T) {
	// Auto rule for an OTP template with a leading signature prefix.
	dialect, verr := BuildProviderDialect(TemplateInput{
		Category: CategoryOTP,
		Content:  "【FDE2E】您的验证码是{{code}}，{{expire}}分钟内有效。",
	}, "验证码模板", "FDE2E", "")
	if verr != nil {
		t.Fatalf("BuildProviderDialect error: %v", verr)
	}
	if dialect.TemplateContent != "您的验证码是${code}，${expire}分钟内有效。" {
		t.Errorf("content = %q", dialect.TemplateContent)
	}
	if dialect.TemplateType != TemplateTypeOTP {
		t.Errorf("template type = %d, want %d", dialect.TemplateType, TemplateTypeOTP)
	}
	if dialect.TemplateRule != `{"code":"numberCaptcha","expire":"others"}` {
		t.Errorf("auto rule = %q", dialect.TemplateRule)
	}
	if strings.Join(dialect.Variables, ",") != "code,expire" {
		t.Errorf("variables = %v", dialect.Variables)
	}

	// Explicit rule overrides; mismatched key set is rejected.
	explicit, verr := BuildProviderDialect(TemplateInput{
		Category: CategoryOTP, Content: "【FDE2E】验证码{{code}}，{{expire}}分钟",
	}, "验证码模板", "FDE2E", `{"code":"numberCaptcha","expire":"numberCaptcha"}`)
	if verr != nil || explicit.TemplateRule != `{"code":"numberCaptcha","expire":"numberCaptcha"}` {
		t.Fatalf("explicit rule = %+v, %v", explicit, verr)
	}
	if _, verr := BuildProviderDialect(TemplateInput{
		Category: CategoryOTP, Content: "【FDE2E】验证码{{code}}",
	}, "验证码模板", "FDE2E", `{"pin":"numberCaptcha"}`); verr == nil {
		t.Error("templateRule key mismatch accepted")
	}

	// Notification template without variables sends no rule.
	none, verr := BuildProviderDialect(TemplateInput{
		Category: CategoryNotification, Content: "【FDE2E】系统维护通知",
	}, "通知", "FDE2E", "")
	if verr != nil || none.TemplateRule != "" || none.TemplateType != TemplateTypeNotification {
		t.Fatalf("notification dialect = %+v, %v", none, verr)
	}

	// Template name over 30 runes rejected.
	longName := strings.Repeat("名", 31)
	if _, verr := BuildProviderDialect(TemplateInput{
		Category: CategoryOTP, Content: "【FDE2E】验证码{{code}}",
	}, longName, "FDE2E", ""); verr == nil {
		t.Error("template name >30 accepted")
	}
	if _, verr := BuildProviderDialect(TemplateInput{
		Category: CategoryOTP, Content: "【FDE2E】验证码{{code}}",
	}, strings.Repeat("名", 30), "FDE2E", ""); verr != nil {
		t.Errorf("template name ==30 rejected: %v", verr)
	}

	// Adjacent variables are rejected in the provider dialect too.
	if _, verr := BuildProviderDialect(TemplateInput{
		Category: CategoryNotification, Content: "您好{{a}}{{b}}",
	}, "通知", "FDE2E", ""); verr == nil {
		t.Error("adjacent variables accepted")
	}
}

func TestBuildProviderDialectRejectsNonHiveDialectAndBrackets(t *testing.T) {
	// A non-matching signature prefix leaves 【】 in the converted content.
	if _, verr := BuildProviderDialect(TemplateInput{
		Category: CategoryNotification, Content: "【Hive】您好{{name}}",
	}, "通知", "FDE2E", ""); verr == nil || !strings.Contains(verr.Message, "【】") {
		t.Errorf("mismatched prefix error = %v, want 【】 rejection", verr)
	}
	// Literal ${price} is not Hive dialect and is rejected before conversion.
	if _, verr := BuildProviderDialect(TemplateInput{
		Category: CategoryNotification, Content: "价格 ${price} 元",
	}, "通知", "FDE2E", ""); verr == nil {
		t.Error("literal ${price} accepted")
	}
	// ${} / stray } in the Hive content: local ParseTemplate does not forbid
	// them, but the provider dialect must.
	for _, content := range []string{"价格 ${} 元", "总计 {{x}} 元}"} {
		if _, verr := BuildProviderDialect(TemplateInput{
			Category: CategoryNotification, Content: content,
		}, "通知", "FDE2E", ""); verr == nil {
			t.Errorf("content %q accepted", content)
		}
	}
	// A literal dollar sign without brace stays allowed.
	if _, verr := BuildProviderDialect(TemplateInput{
		Category: CategoryNotification, Content: "余额 $ {{x}} 元",
	}, "通知", "FDE2E", ""); verr != nil {
		t.Errorf("literal $ rejected: %v", verr)
	}
}

func TestValidateProviderContent(t *testing.T) {
	valid := []struct {
		content  string
		signName string
	}{
		{"【FDE2E】您的验证码是{{code}}，5分钟内有效。", "FDE2E"},
		{"您好{{name}}。", ""},
		{"您好{{name}}。", "FDE2E"},
		{"余额 $ {{x}} 元", "FDE2E"},
	}
	for _, tc := range valid {
		if verr := ValidateProviderContent(tc.content, tc.signName); verr != nil {
			t.Errorf("ValidateProviderContent(%q, %q) = %v", tc.content, tc.signName, verr)
		}
	}
	invalid := []struct {
		name    string
		content string
		sign    string
		want    string
	}{
		{"mismatched prefix", "【Hive】您好{{name}}", "FDE2E", "【】"},
		{"no sign leaves prefix", "【Hive】您好{{name}}", "", "【】"},
		{"literal dollar brace", "价格 ${price} 元，{{name}} 下单。", "FDE2E", "${"},
		{"empty placeholder", "价格 ${} 元", "FDE2E", "${"},
		{"stray brace", "总计 {{x}} 元}", "FDE2E", "孤立"},
	}
	for _, tc := range invalid {
		verr := ValidateProviderContent(tc.content, tc.sign)
		if verr == nil || !strings.Contains(verr.Message, tc.want) {
			t.Errorf("%s: ValidateProviderContent(%q, %q) = %v, want %q", tc.name, tc.content, tc.sign, verr, tc.want)
		}
	}
}

func TestValidateProviderSignName(t *testing.T) {
	for _, valid := range []string{"Hive", "FDE2E", "ab", "签名名称", "A12345678901234567"} {
		if verr := ValidateProviderSignName(valid); verr != nil {
			t.Errorf("ValidateProviderSignName(%q) = %v", valid, verr)
		}
	}
	for _, invalid := range []string{"", "a", "A1234567890123456789", "【Hive】", "Hive(测试)", "Hive 测试", "Hive[1]"} {
		if verr := ValidateProviderSignName(invalid); verr == nil {
			t.Errorf("ValidateProviderSignName(%q) accepted", invalid)
		}
	}
}
