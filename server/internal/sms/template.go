package sms

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"
)

// Variable metadata stored in sms_templates.variables (JSON array).
type VariableSpec struct {
	Key       string `json:"key"`
	Required  bool   `json:"required"`
	MaxLength int    `json:"maxLength,omitempty"`
}

// TemplateInput is the neutral template definition validated before storage.
type TemplateInput struct {
	Category  string
	Content   string
	Variables []VariableSpec
}

// ValidationError is a field-level template validation failure.
type ValidationError struct {
	Location string
	Message  string
}

func (e *ValidationError) Error() string { return e.Message }

var (
	templateVarRef    = regexp.MustCompile(`\{\{([^}]*)\}\}`)
	templateVarName   = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]{0,34}$`)
	otpKeywordPattern = regexp.MustCompile(`验证码|注册码|校验码|动态码`)
	marketingOptOut   = "拒收请回复R"
	allBlank          = regexp.MustCompile(`^\s*$`)
)

// ValidateCategory checks the neutral category enum.
func ValidateCategory(category string) *ValidationError {
	switch category {
	case CategoryOTP, CategoryNotification, CategoryMarketing:
		return nil
	default:
		return &ValidationError{Location: "body.category", Message: "category 只能是 otp、notification 或 marketing"}
	}
}

// ParseTemplate validates the Hive standard dialect and returns the ordered
// variable specs. Rules: `{{name}}` with name ^[A-Za-z][A-Za-z0-9_]{0,34}$,
// unique, never adjacent, template not all-variable; OTP templates must name a
// verification system; marketing templates must end with 拒收请回复R.
func ParseTemplate(in TemplateInput) ([]VariableSpec, *ValidationError) {
	if verr := ValidateCategory(in.Category); verr != nil {
		return nil, verr
	}
	content := strings.TrimSpace(in.Content)
	if content == "" {
		return nil, &ValidationError{Location: "body.content", Message: "模板内容不能为空"}
	}
	if utf8.RuneCountInString(content) > 500 {
		return nil, &ValidationError{Location: "body.content", Message: "模板内容不能超过 500 字"}
	}
	if allBlank.MatchString(content) {
		return nil, &ValidationError{Location: "body.content", Message: "模板内容不能全为空白"}
	}
	// Reject malformed single-brace or unclosed placeholders early so users get
	// a clear message instead of silent literal text.
	if strings.Contains(content, "{{") || strings.Contains(content, "}}") {
		// every {{ must close cleanly
		if strings.Count(content, "{{") != strings.Count(content, "}}") {
			return nil, &ValidationError{Location: "body.content", Message: "模板变量括号不匹配"}
		}
	}

	locs := templateVarRef.FindAllStringSubmatchIndex(content, -1)
	if len(locs) == 0 {
		if in.Category == CategoryOTP {
			return nil, &ValidationError{Location: "body.content", Message: "验证码类模板必须包含变量（如 {{code}}）"}
		}
		if in.Category == CategoryMarketing && !strings.HasSuffix(content, marketingOptOut) {
			return nil, &ValidationError{Location: "body.content", Message: "营销类模板必须以「拒收请回复R」结尾"}
		}
		return []VariableSpec{}, nil
	}
	seen := map[string]bool{}
	var specs []VariableSpec
	prevEnd := -1
	nonVarRunes := 0
	lastVarEnd := -1
	for _, loc := range locs {
		start, end := loc[0], loc[1]
		name := content[loc[2]:loc[3]]
		if !templateVarName.MatchString(name) {
			return nil, &ValidationError{Location: "body.content",
				Message: fmt.Sprintf("模板变量名 %q 不合法（字母开头，仅字母数字下划线，1–35 位）", name)}
		}
		if seen[name] {
			return nil, &ValidationError{Location: "body.content", Message: fmt.Sprintf("模板变量 %s 重复出现", name)}
		}
		seen[name] = true
		if prevEnd == start {
			return nil, &ValidationError{Location: "body.content", Message: "模板变量不能相邻"}
		}
		if strings.TrimSpace(content[prevEnd+1:start]) != "" {
			nonVarRunes += utf8.RuneCountInString(strings.TrimSpace(content[prevEnd+1 : start]))
		}
		prevEnd = end
		lastVarEnd = end
		specs = append(specs, VariableSpec{Key: name, Required: true, MaxLength: 35})
	}
	if lastVarEnd >= 0 && strings.TrimSpace(content[lastVarEnd:]) != "" {
		nonVarRunes += utf8.RuneCountInString(strings.TrimSpace(content[lastVarEnd:]))
	}
	if nonVarRunes == 0 {
		return nil, &ValidationError{Location: "body.content", Message: "模板不能只由变量构成"}
	}
	if in.Category == CategoryOTP && !otpKeywordPattern.MatchString(content) {
		return nil, &ValidationError{Location: "body.content", Message: "验证码类模板必须包含「验证码 / 注册码 / 校验码 / 动态码」之一"}
	}
	if in.Category == CategoryMarketing && !strings.HasSuffix(content, marketingOptOut) {
		return nil, &ValidationError{Location: "body.content", Message: "营销类模板必须以「拒收请回复R」结尾"}
	}
	if len(specs) > 20 {
		return nil, &ValidationError{Location: "body.content", Message: "模板变量数量不能超过 20 个"}
	}
	// If the caller supplied variable metadata, validate keys match exactly.
	if len(in.Variables) > 0 {
		provided := map[string]VariableSpec{}
		for _, v := range in.Variables {
			key := strings.TrimSpace(v.Key)
			if key == "" || !templateVarName.MatchString(key) {
				return nil, &ValidationError{Location: "body.variables", Message: "变量元数据的 key 不合法"}
			}
			if !seen[key] {
				return nil, &ValidationError{Location: "body.variables", Message: fmt.Sprintf("变量元数据 %s 未在模板中出现", key)}
			}
			if _, dup := provided[key]; dup {
				return nil, &ValidationError{Location: "body.variables", Message: fmt.Sprintf("变量元数据 %s 重复", key)}
			}
			maxLen := v.MaxLength
			if maxLen < 0 {
				maxLen = 0
			}
			if maxLen > 35 {
				return nil, &ValidationError{Location: "body.variables", Message: "变量最大长度不能超过 35"}
			}
			provided[key] = VariableSpec{Key: key, Required: true, MaxLength: maxLen}
		}
		if len(provided) != len(specs) {
			return nil, &ValidationError{Location: "body.variables", Message: "变量元数据必须覆盖模板中的全部变量"}
		}
		out := make([]VariableSpec, 0, len(specs))
		for _, spec := range specs {
			out = append(out, provided[spec.Key])
		}
		return out, nil
	}
	return specs, nil
}

// RenderTemplate substitutes `{{name}}` with parameters and returns an error
// naming missing or unknown keys (and enforcing the 35-char variable ceiling).
func RenderTemplate(content string, specs []VariableSpec, params map[string]string) (string, error) {
	known := map[string]VariableSpec{}
	for _, spec := range specs {
		known[spec.Key] = spec
	}
	missing := make([]string, 0)
	for key, spec := range known {
		if spec.Required {
			if _, ok := params[key]; !ok {
				missing = append(missing, key)
			}
		}
	}
	sort.Strings(missing)
	if len(missing) > 0 {
		return "", fmt.Errorf("缺少模板参数：%s", strings.Join(missing, ", "))
	}
	for key := range params {
		if _, ok := known[key]; !ok {
			return "", fmt.Errorf("模板参数 %s 未在模板中定义", key)
		}
	}
	for key, value := range params {
		spec := known[key]
		limit := spec.MaxLength
		if limit <= 0 {
			limit = 35
		}
		if utf8.RuneCountInString(value) > limit {
			return "", fmt.Errorf("模板参数 %s 超过最大长度 %d", key, limit)
		}
	}
	out := templateVarRef.ReplaceAllStringFunc(content, func(token string) string {
		name := token[2 : len(token)-2]
		return params[name]
	})
	return out, nil
}

// ExtractVariables returns the ordered unique variable names in content.
func ExtractVariables(content string) []string {
	seen := map[string]bool{}
	out := make([]string, 0)
	for _, loc := range templateVarRef.FindAllStringSubmatchIndex(content, -1) {
		name := content[loc[2]:loc[3]]
		if !seen[name] {
			seen[name] = true
			out = append(out, name)
		}
	}
	return out
}
