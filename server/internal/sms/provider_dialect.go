package sms

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

// Provider template dialect conversion: Hive stores templates in the neutral
// `{{var}}` dialect with an optional leading `【signName】` prefix; Alibaba
// Cloud Dysmsapi expects `${var}` placeholders, a numeric TemplateType and a
// JSON TemplateRule describing every variable.

// Aliyun Dysmsapi TemplateType codes.
const (
	TemplateTypeOTP          = 0
	TemplateTypeNotification = 1
	TemplateTypeMarketing    = 2
)

// Aliyun TemplateRule variable classes.
const (
	TemplateRuleNumberCaptcha = "numberCaptcha"
	TemplateRuleOthers        = "others"
)

// ProviderTemplateNameMaxRunes is Aliyun's TemplateName ceiling.
const ProviderTemplateNameMaxRunes = 30

// TemplateRule key/value shapes accepted from callers.
var (
	templateRuleValuePattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]{0,34}$`)
	placeholderRef           = regexp.MustCompile(`\$\{([^}]*)\}`)
)

// ProviderTemplateType maps the neutral category onto Aliyun TemplateType.
func ProviderTemplateType(category string) (int, *ValidationError) {
	switch strings.TrimSpace(category) {
	case CategoryOTP:
		return TemplateTypeOTP, nil
	case CategoryNotification:
		return TemplateTypeNotification, nil
	case CategoryMarketing:
		return TemplateTypeMarketing, nil
	default:
		return 0, &ValidationError{Location: "body.category", Message: "category 只能是 otp、notification 或 marketing"}
	}
}

// ConvertTemplateContent translates the Hive template dialect into the
// Dysmsapi dialect: `{{var}}` becomes `${var}` (same order), and a leading
// `【<signName>】` prefix matching the related signature is stripped. Leading
// and trailing whitespace around the content/prefix is tolerated.
func ConvertTemplateContent(content, signName string) string {
	text := strings.TrimSpace(content)
	sign := strings.TrimSpace(signName)
	if sign != "" {
		prefix := "【" + sign + "】"
		if strings.HasPrefix(text, prefix) {
			text = strings.TrimSpace(strings.TrimPrefix(text, prefix))
		}
	}
	return templateVarRef.ReplaceAllStringFunc(text, func(token string) string {
		return "${" + token[2:len(token)-2] + "}"
	})
}

// ProviderSignNameMaxRunes is Aliyun's signature name ceiling enforced before
// submitting a signature application. Local registration keeps its historical
// 2–25 range; the tighter provider rule is only checked at submit time.
const ProviderSignNameMaxRunes = 18

var (
	signNameForbiddenChars = "【】()[]"
	providerSignNameBad    = regexp.MustCompile(`[【】()\[\]\s]`)
)

// ValidateProviderSignName enforces Aliyun's signature name rule at submit
// time: 2–18 characters and no 【】()[] brackets or whitespace.
func ValidateProviderSignName(name string) *ValidationError {
	trimmed := strings.TrimSpace(name)
	if n := utf8.RuneCountInString(trimmed); n < 2 || n > ProviderSignNameMaxRunes {
		return &ValidationError{Location: "body.name",
			Message: fmt.Sprintf("签名名称须 2–18 字且不含%s或空格（阿里云签名规范）", signNameForbiddenChars)}
	}
	if providerSignNameBad.MatchString(trimmed) {
		return &ValidationError{Location: "body.name",
			Message: fmt.Sprintf("签名名称须 2–18 字且不含%s或空格（阿里云签名规范）", signNameForbiddenChars)}
	}
	return nil
}

// ValidateProviderTemplateName enforces the Aliyun TemplateName ceiling (≤30
// runes, non-empty).
func ValidateProviderTemplateName(name string) *ValidationError {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return &ValidationError{Location: "body.name", Message: "模板名称不能为空"}
	}
	if utf8.RuneCountInString(trimmed) > ProviderTemplateNameMaxRunes {
		return &ValidationError{Location: "body.name",
			Message: fmt.Sprintf("模板名称不能超过 %d 字（阿里云模板名上限）", ProviderTemplateNameMaxRunes)}
	}
	return nil
}

// validateProviderContent applies the provider-dialect content rules after
// conversion: no leftover 【】 signature brackets (the related sign is carried
// by RelatedSignName), every `${...}` placeholder must be well-formed and
// non-empty, and a `}` outside a placeholder is rejected.
func validateProviderContent(content string) *ValidationError {
	if strings.ContainsAny(content, "【】") {
		return &ValidationError{Location: "body.content",
			Message: "模板内容不能包含【】签名括号（关联签名由签名配置提供）"}
	}
	for i := 0; i < len(content); {
		if strings.HasPrefix(content[i:], "${") {
			end := strings.IndexByte(content[i+2:], '}')
			if end < 0 {
				return &ValidationError{Location: "body.content",
					Message: "模板内容包含未闭合的 ${ 变量占位；变量请使用 {{var}} 方言"}
			}
			name := content[i+2 : i+2+end]
			if name == "" {
				return &ValidationError{Location: "body.content",
					Message: "模板内容不能包含空变量占位 ${}；变量请使用 {{var}} 方言"}
			}
			if !templateVarName.MatchString(name) {
				return &ValidationError{Location: "body.content",
					Message: "模板变量占位不合法；变量请使用 {{var}} 方言"}
			}
			i += 2 + end + 1
			continue
		}
		if content[i] == '}' {
			return &ValidationError{Location: "body.content",
				Message: "模板内容不能包含孤立的 }；变量请使用 {{var}} 方言"}
		}
		i++
	}
	return nil
}

// DefaultTemplateRule builds the auto-generated TemplateRule JSON for the
// ordered variables: OTP templates map a lone variable (or one named "code")
// to numberCaptcha and everything else to others; notification/marketing
// variables are always others. Empty variables yield "" (no TemplateRule
// parameter is sent).
func DefaultTemplateRule(category string, variables []string) string {
	if len(variables) == 0 {
		return ""
	}
	rule := make(map[string]string, len(variables))
	for _, name := range variables {
		value := TemplateRuleOthers
		if category == CategoryOTP && (len(variables) == 1 || name == "code") {
			value = TemplateRuleNumberCaptcha
		}
		rule[name] = value
	}
	encoded, _ := json.Marshal(rule)
	return string(encoded)
}

// ParseTemplateRule validates an explicit TemplateRule JSON string: it must be
// a JSON object whose key set exactly equals the template's variables, with
// identifier-shaped rule values. It returns the canonical JSON encoding.
func ParseTemplateRule(raw string, variables []string) (string, *ValidationError) {
	trimmed := strings.TrimSpace(raw)
	var parsed map[string]any
	if err := json.Unmarshal([]byte(trimmed), &parsed); err != nil || parsed == nil {
		return "", &ValidationError{Location: "body.templateRule", Message: "templateRule 必须是 JSON 对象字符串，如 {\"code\":\"numberCaptcha\"}"}
	}
	if len(parsed) != len(variables) {
		return "", &ValidationError{Location: "body.templateRule", Message: "templateRule 的变量集合必须与模板变量一致"}
	}
	out := make(map[string]string, len(variables))
	for _, name := range variables {
		value, ok := parsed[name]
		if !ok {
			return "", &ValidationError{Location: "body.templateRule", Message: "templateRule 的变量集合必须与模板变量一致"}
		}
		text, ok := value.(string)
		if !ok || !templateRuleValuePattern.MatchString(text) {
			return "", &ValidationError{Location: "body.templateRule", Message: "templateRule 的取值必须是非空标识符（如 numberCaptcha / others）"}
		}
		out[name] = text
	}
	encoded, _ := json.Marshal(out)
	return string(encoded), nil
}

// ProviderDialect is the translated template payload ready for the provider.
type ProviderDialect struct {
	TemplateName    string
	TemplateContent string
	TemplateType    int
	Variables       []string
	TemplateRule    string
}

// ValidateProviderContent validates one raw Hive template content against the
// provider dialect rules without doing template-name/category/rule work. The
// related signature name (may be empty) is used to strip a matching leading
// 【sign】 prefix; it lets callers reject malformed content before resolving
// the related signature. BuildProviderDialect performs the same checks as part
// of the full conversion.
func ValidateProviderContent(inContent, signName string) *ValidationError {
	_, _, verr := convertAndValidateProviderContent(inContent, signName)
	return verr
}

// convertAndValidateProviderContent converts the Hive dialect and applies the
// provider content rules, returning the converted content and its ordered
// variable names.
func convertAndValidateProviderContent(inContent, signName string) (string, []string, *ValidationError) {
	if strings.Contains(inContent, "${") {
		return "", nil, &ValidationError{Location: "body.content",
			Message: "模板内容不能包含 ${；变量请使用 {{var}} 方言"}
	}
	content := ConvertTemplateContent(inContent, signName)
	if content == "" {
		return "", nil, &ValidationError{Location: "body.content", Message: "模板内容不能为空"}
	}
	if utf8.RuneCountInString(content) > 500 {
		return "", nil, &ValidationError{Location: "body.content", Message: "模板内容不能超过 500 字"}
	}
	if verr := validateProviderContent(content); verr != nil {
		return "", nil, verr
	}
	variables := extractPlaceholderVariables(content)
	if len(markersAdjacent(content)) > 0 {
		return "", nil, &ValidationError{Location: "body.content", Message: "模板变量不能相邻"}
	}
	if len(variables) > 20 {
		return "", nil, &ValidationError{Location: "body.content", Message: "模板变量数量不能超过 20 个"}
	}
	return content, variables, nil
}

// BuildProviderDialect converts one stored Hive template into the Dysmsapi
// submission payload. explicitRule, when non-empty, overrides the generated
// TemplateRule after validation against the content variables.
func BuildProviderDialect(in TemplateInput, templateName, signName, explicitRule string) (ProviderDialect, *ValidationError) {
	trimmedName := strings.TrimSpace(templateName)
	if verr := ValidateProviderTemplateName(trimmedName); verr != nil {
		return ProviderDialect{}, verr
	}
	templateType, verr := ProviderTemplateType(in.Category)
	if verr != nil {
		return ProviderDialect{}, verr
	}
	content, variables, verr := convertAndValidateProviderContent(in.Content, signName)
	if verr != nil {
		return ProviderDialect{}, verr
	}
	rule := ""
	if strings.TrimSpace(explicitRule) != "" {
		parsed, ruleErr := ParseTemplateRule(explicitRule, variables)
		if ruleErr != nil {
			return ProviderDialect{}, ruleErr
		}
		if len(variables) > 0 {
			rule = parsed
		}
	} else if len(variables) > 0 {
		rule = DefaultTemplateRule(in.Category, variables)
	}
	return ProviderDialect{
		TemplateName:    trimmedName,
		TemplateContent: content,
		TemplateType:    templateType,
		Variables:       variables,
		TemplateRule:    rule,
	}, nil
}

// markersAdjacent returns the variable names that appear immediately next to
// another `${var}` placeholder (the provider rejects adjacent variables and
// there is no literal text between them).
func markersAdjacent(content string) []string {
	locs := placeholderRef.FindAllStringSubmatchIndex(content, -1)
	var adjacent []string
	for i := 1; i < len(locs); i++ {
		if locs[i][0] == locs[i-1][1] {
			adjacent = append(adjacent, content[locs[i][2]:locs[i][3]])
		}
	}
	return adjacent
}

// extractPlaceholderVariables returns the ordered unique `${var}` names in a
// provider-dialect content string.
func extractPlaceholderVariables(content string) []string {
	seen := map[string]bool{}
	out := make([]string, 0)
	for _, loc := range placeholderRef.FindAllStringSubmatchIndex(content, -1) {
		name := content[loc[2]:loc[3]]
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		out = append(out, name)
	}
	return out
}

var providerVarRef = regexp.MustCompile(`\$\{([A-Za-z][A-Za-z0-9_]{0,34})\}`)

// ProviderToNeutralContent converts provider-dialect `${var}` placeholders
// back to the Hive standard `{{var}}` dialect. Used when importing templates
// listed from a provider (QuerySmsTemplateList). Unmatched text (including
// malformed placeholders) is preserved literally.
func ProviderToNeutralContent(content string) string {
	return providerVarRef.ReplaceAllString(content, "{{$1}}")
}

// defaultImportedVarMaxLength mirrors ParseTemplate's default maxLength for a
// variable that the content does not otherwise constrain.
const defaultImportedVarMaxLength = 35

// ImportedTemplateVariables derives variable specs for a template imported
// from a provider listing: one spec per unique `{{var}}` in call-site order,
// all required, matching ParseTemplate's defaults (isUniqueViolation-free).
func ImportedTemplateVariables(content string) []VariableSpec {
	names := ExtractVariables(content)
	seen := map[string]bool{}
	specs := make([]VariableSpec, 0, len(names))
	for _, name := range names {
		if seen[name] {
			continue
		}
		seen[name] = true
		specs = append(specs, VariableSpec{Key: name, Required: true, MaxLength: defaultImportedVarMaxLength})
	}
	return specs
}
