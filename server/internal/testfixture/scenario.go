// Package testfixture implements the Shift-Left test fixture harness
// (change feat-test-fixture-harness): a declarative scenario describes the
// test accounts and multi-step data setup, Apply creates all of it inside one
// database transaction (any failure rolls the whole run back), and Cleanup
// removes it in two phases — mailboxes are soft-deleted and their engine
// accounts destroyed by the mail reconciler BEFORE the accounts are deleted —
// so no orphan Stalwart engine account is ever left behind.
//
// Secrets (generated passwords and API token plaintexts) are returned ONCE in
// Handles and never persisted in test_fixture_runs.spec/meta, audit rows or
// logs. Admin HTTP endpoints live in internal/httpapi (test_fixtures.go); the
// QA JS client lives in qa/lib/test-fixtures.mjs.
package testfixture

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jixoai/fde2e-hive/server/internal/apierr"
)

// Limits enforced on every scenario (declared in the spec delta).
const (
	MaxAccounts      = 50
	MaxSteps         = 200
	MaxScenarioBytes = 256 * 1024
	MaxTTLMinutes    = 1440
	MaxNameRunes     = 128
)

// Step operation names.
const (
	OpCreateAccount        = "create_account"
	OpGrantCapability      = "grant_capability"
	OpRevokeCapability     = "revoke_capability"
	OpSetAttribute         = "set_attribute"
	OpCreateAPIToken       = "create_api_token"
	OpCreateMailbox        = "create_mailbox"
	OpUpdateMailbox        = "update_mailbox"
	OpSetMailboxStatus     = "set_mailbox_status"
	OpAttachAgent          = "attach_agent"
	OpIssueAttachmentToken = "issue_attachment_token"
	OpReconcileMail        = "reconcile_mail"
	OpRevokeAPIToken       = "revoke_api_token"
	OpRevokeAttachment     = "revoke_attachment"
)

// Scenario is the declarative fixture description accepted by Apply and the
// admin HTTP API. JSON decoding rejects unknown fields so a typo fails loudly.
type Scenario struct {
	Name        string        `json:"name,omitempty" doc:"夹具运行名称（仅用于展示与审计）"`
	TTLMinutes  int           `json:"ttlMinutes,omitempty" doc:"本 run 的自动清理寿命（分钟；缺省用服务端配置 TTL，范围 5–1440）"`
	AutoCleanup *bool         `json:"autoCleanup,omitempty" doc:"是否由 TTL janitor 自动清理（缺省 true）"`
	Accounts    []AccountSpec `json:"accounts,omitempty" doc:"声明式账号（按声明顺序创建；最多 50 个）"`
	Steps       []Step        `json:"steps,omitempty" doc:"账号创建之后按顺序执行的步骤（最多 200 步）"`
}

// AccountSpec declares one fixture account. Key is the handle name referenced
// by later steps; the other fields mirror the admin account-create contract.
type AccountSpec struct {
	Key                string                     `json:"key" doc:"句柄 key（run 内唯一）"`
	Username           *string                    `json:"username,omitempty" doc:"用户名（缺省自动生成 fx+runid+key）"`
	DisplayName        string                     `json:"displayName,omitempty" doc:"展示名（缺省＝用户名）"`
	Realm              string                     `json:"realm,omitempty" doc:"internal|external（缺省 internal）"`
	ActorKind          string                     `json:"actorKind,omitempty" doc:"human|agent（缺省 human；agent 仅 internal）"`
	Role               string                     `json:"role,omitempty" doc:"user|admin（admin 仅 internal human）"`
	Status             string                     `json:"status,omitempty" doc:"active|banned（缺省 active）"`
	MustChangePassword bool                       `json:"mustChangePassword,omitempty" doc:"是否强制首登改密（缺省 false）"`
	Password           *string                    `json:"password,omitempty" doc:"初始密码（缺省生成一次性强密码）"`
	Capabilities       []string                   `json:"capabilities,omitempty" doc:"建号后直接授予的能力 slug 列表"`
	Attributes         map[string]json.RawMessage `json:"attributes,omitempty" doc:"建号后写入的账号属性（key → JSON）"`
	Email              string                     `json:"email,omitempty" doc:"可选联系/登录邮箱身份（仅 internal 账号；写入 account_emails）"`
}

// Step is one ordered operation executed inside the run's transaction. A
// single struct carries every op's typed fields; validateStepFields rejects
// fields that do not belong to the op so typos cannot be silently ignored.
type Step struct {
	Op string `json:"op" doc:"操作名"`

	// create_account
	Key                string                     `json:"key,omitempty"`
	Username           *string                    `json:"username,omitempty"`
	Realm              string                     `json:"realm,omitempty"`
	ActorKind          string                     `json:"actorKind,omitempty"`
	Role               string                     `json:"role,omitempty"`
	MustChangePassword bool                       `json:"mustChangePassword,omitempty"`
	Password           *string                    `json:"password,omitempty"`
	Capabilities       []string                   `json:"capabilities,omitempty"`
	Attributes         map[string]json.RawMessage `json:"attributes,omitempty"`
	Email              string                     `json:"email,omitempty"`

	// shared / targets
	Account        string          `json:"account,omitempty"`
	Capability     string          `json:"capability,omitempty"`
	ExpiresInDays  *int            `json:"expiresInDays,omitempty"`
	AttributeKey   string          `json:"attributeKey,omitempty"`
	Value          json.RawMessage `json:"value,omitempty"`
	Name           string          `json:"name,omitempty"`
	Scopes         []string        `json:"scopes,omitempty"`
	Label          string          `json:"label,omitempty"`
	LocalPart      string          `json:"localPart,omitempty"`
	DisplayName    string          `json:"displayName,omitempty"`
	QuotaBytes     int64           `json:"quotaBytes,omitempty"`
	Mailbox        string          `json:"mailbox,omitempty"`
	Status         string          `json:"status,omitempty"`
	Agent          string          `json:"agent,omitempty"`
	Mentor         string          `json:"mentor,omitempty"`
	Token          string          `json:"token,omitempty"`
	TimeoutSeconds int             `json:"timeoutSeconds,omitempty"`
}

var (
	handleKeyPattern    = regexp.MustCompile(`^[A-Za-z0-9_-]{1,32}$`)
	attributeKeyPattern = regexp.MustCompile(`^[a-z][a-z0-9_.-]{0,63}$`)
	emailPattern        = regexp.MustCompile(`^[^@\s]+@[^@\s]+\.[^@\s]+$`)
)

func validationErr(message, location string) *apierr.Error {
	e := apierr.New(400, apierr.CodeValidation, message)
	if location != "" {
		e = e.WithDetails(apierr.Detail{Message: message, Location: location})
	}
	return e
}

func invalidScenario(raw []byte) *apierr.Error {
	if len(raw) > MaxScenarioBytes {
		return apierr.New(400, apierr.CodeValidation, "夹具场景过大").
			WithDetails(apierr.Detail{Message: "场景 JSON 不得超过 256 KiB", Location: "body"})
	}
	return apierr.New(400, apierr.CodeValidation, "夹具场景 JSON 无效").
		WithDetails(apierr.Detail{Message: "场景必须是合法 JSON，且不得包含未知字段", Location: "body"})
}

// ParseScenario decodes and validates a scenario JSON document. Unknown fields
// are rejected (DisallowUnknownFields) so a typo such as "accuonts" fails
// loudly instead of silently producing an empty run.
func ParseScenario(raw []byte) (*Scenario, *apierr.Error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil, validationErr("夹具场景不能为空", "body")
	}
	if len(raw) > MaxScenarioBytes {
		return nil, invalidScenario(raw)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var scene Scenario
	if err := dec.Decode(&scene); err != nil {
		e := invalidScenario(raw)
		e.WithDetails(apierr.Detail{Message: err.Error(), Location: "body"})
		return nil, e
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return nil, invalidScenario(raw)
	}
	if apiErr := scene.Validate(); apiErr != nil {
		return nil, apiErr
	}
	return &scene, nil
}

// Validate checks the scenario's shape and static invariants (no database
// access). Apply calls it again so Go callers cannot bypass it.
func (s *Scenario) Validate() *apierr.Error {
	if s == nil {
		return validationErr("夹具场景不能为空", "body")
	}
	if strings.ContainsRune(s.Name, 0) || utf8.RuneCountInString(s.Name) > MaxNameRunes {
		return validationErr("夹具运行名称过长（最长 128 字符）", "body.name")
	}
	if s.TTLMinutes != 0 && (s.TTLMinutes < MinTTLMinutes || s.TTLMinutes > MaxTTLMinutes) {
		return validationErr("ttlMinutes 须在 5–1440 之间", "body.ttlMinutes")
	}
	if len(s.Accounts) > MaxAccounts {
		return validationErr("场景账号数超过上限 50", "body.accounts")
	}
	if len(s.Steps) > MaxSteps {
		return validationErr("场景步骤数超过上限 200", "body.steps")
	}

	keys := make(map[string]bool, len(s.Accounts))
	totalAccounts := 0
	for i := range s.Accounts {
		spec := &s.Accounts[i]
		if apiErr := validateAccountSpec(spec, "body.accounts["+itoa(i)+"]"); apiErr != nil {
			return apiErr
		}
		if keys[spec.Key] {
			return validationErr("账号 key 重复："+spec.Key, "body.accounts["+itoa(i)+"].key")
		}
		keys[spec.Key] = true
		totalAccounts++
	}

	for i := range s.Steps {
		step := &s.Steps[i]
		if apiErr := validateStep(step, i, totalAccounts); apiErr != nil {
			return apiErr
		}
		if step.Op == OpCreateAccount {
			if keys[step.Key] {
				return validationErr("账号 key 重复："+step.Key, "body.steps["+itoa(i)+"].key")
			}
			keys[step.Key] = true
			totalAccounts++
			if totalAccounts > MaxAccounts {
				return validationErr("场景账号总数超过上限 50", "body.steps")
			}
		}
	}
	return nil
}

func validateAccountSpec(spec *AccountSpec, loc string) *apierr.Error {
	if !handleKeyPattern.MatchString(spec.Key) {
		return validationErr("账号 key 须为 1–32 位字母/数字/下划线/连字符", loc+".key")
	}
	if spec.Username != nil {
		if _, err := normalizeAccountUsername(*spec.Username); err != nil {
			return validationErr("用户名须为 3-30 位小写字母或数字且不得为保留词", loc+".username")
		}
	}
	if utf8.RuneCountInString(spec.DisplayName) > 64 {
		return validationErr("显示名过长（最长 64 字符）", loc+".displayName")
	}
	realm, actorKind, role, status, apiErr := normalizeAccountKinds(spec.Realm, spec.ActorKind, spec.Role, spec.Status, loc)
	if apiErr != nil {
		return apiErr
	}
	_, _, _, _ = realm, actorKind, role, status
	if spec.Password != nil {
		if apiErr := validatePasswordPolicy(*spec.Password, loc+".password"); apiErr != nil {
			return apiErr
		}
	}
	for slugIdx, slug := range spec.Capabilities {
		if strings.TrimSpace(slug) == "" || utf8.RuneCountInString(slug) > 64 {
			return validationErr("能力 slug 不合法", loc+".capabilities["+itoa(slugIdx)+"]")
		}
	}
	for key, value := range spec.Attributes {
		if apiErr := validateAttributeShape(key, value, loc+".attributes."+key); apiErr != nil {
			return apiErr
		}
	}
	if spec.Email != "" {
		if apiErr := validateEmailIdentity(spec.Email, realm, loc+".email"); apiErr != nil {
			return apiErr
		}
	}
	return nil
}

// normalizeAccountKinds applies the shared defaults and the same constraints
// as adminCreateAccount: agent requires internal; admin role requires internal
// human; status active|banned.
func normalizeAccountKinds(realm, actorKind, role, status, loc string) (string, string, string, string, *apierr.Error) {
	realm = strings.TrimSpace(realm)
	if realm == "" {
		realm = "internal"
	}
	if realm != "internal" && realm != "external" {
		return "", "", "", "", validationErr("账号 realm 不合法（只支持 internal 或 external）", loc+".realm")
	}
	actorKind = strings.TrimSpace(actorKind)
	if actorKind == "" {
		actorKind = "human"
	}
	if actorKind != "human" && actorKind != "agent" {
		return "", "", "", "", validationErr("主体类型不合法（只支持 human 或 agent）", loc+".actorKind")
	}
	if actorKind == "agent" && realm != "internal" {
		return "", "", "", "", validationErr("AI 员工只能创建在内部 realm", loc+".actorKind")
	}
	role = strings.TrimSpace(role)
	if role == "" {
		role = "user"
	}
	if role != "user" && role != "admin" {
		return "", "", "", "", validationErr("role 只支持 user 或 admin", loc+".role")
	}
	if role == "admin" && (realm != "internal" || actorKind != "human") {
		return "", "", "", "", validationErr("仅 internal human 账号可以设为管理员", loc+".role")
	}
	status = strings.TrimSpace(status)
	if status == "" {
		status = "active"
	}
	if status != "active" && status != "banned" {
		return "", "", "", "", validationErr("status 只支持 active 或 banned", loc+".status")
	}
	return realm, actorKind, role, status, nil
}

func validatePasswordPolicy(password, loc string) *apierr.Error {
	n := utf8.RuneCountInString(password)
	if n < 10 || n > 128 {
		return validationErr("密码须为 10–128 个字符", loc)
	}
	return nil
}

func validateAttributeShape(key string, raw json.RawMessage, loc string) *apierr.Error {
	if !attributeKeyPattern.MatchString(key) {
		return validationErr("属性 key 不合法（小写字母开头，仅 a-z0-9_.-，最长 64）", loc)
	}
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" || !json.Valid([]byte(trimmed)) {
		return validationErr("属性值必须是合法 JSON", loc)
	}
	if len(trimmed) > 4096 {
		return validationErr("属性值过大（序列化后不得超过 4096 字节）", loc)
	}
	return nil
}

func validateEmailIdentity(email, realm, loc string) *apierr.Error {
	trimmed := strings.ToLower(strings.TrimSpace(email))
	if len(trimmed) < 3 || len(trimmed) > 254 || !emailPattern.MatchString(trimmed) {
		return validationErr("邮箱身份格式不合法", loc)
	}
	if realm != "internal" {
		return validationErr("仅 internal 账号可以设置邮箱身份", loc)
	}
	if trimmed != email {
		return validationErr("邮箱身份须为小写", loc)
	}
	return nil
}

// stepFieldSet is the set of JSON field names present (non-zero) on a step.
func stepFieldSet(st *Step) []string {
	fields := make([]string, 0, 16)
	if st.Key != "" {
		fields = append(fields, "key")
	}
	if st.Username != nil {
		fields = append(fields, "username")
	}
	if st.Realm != "" {
		fields = append(fields, "realm")
	}
	if st.ActorKind != "" {
		fields = append(fields, "actorKind")
	}
	if st.Role != "" {
		fields = append(fields, "role")
	}
	if st.MustChangePassword {
		fields = append(fields, "mustChangePassword")
	}
	if st.Password != nil {
		fields = append(fields, "password")
	}
	if len(st.Capabilities) > 0 {
		fields = append(fields, "capabilities")
	}
	if len(st.Attributes) > 0 {
		fields = append(fields, "attributes")
	}
	if st.Email != "" {
		fields = append(fields, "email")
	}
	if st.Account != "" {
		fields = append(fields, "account")
	}
	if st.Capability != "" {
		fields = append(fields, "capability")
	}
	if st.ExpiresInDays != nil {
		fields = append(fields, "expiresInDays")
	}
	if st.AttributeKey != "" {
		fields = append(fields, "attributeKey")
	}
	if len(st.Value) > 0 {
		fields = append(fields, "value")
	}
	if st.Name != "" {
		fields = append(fields, "name")
	}
	if len(st.Scopes) > 0 {
		fields = append(fields, "scopes")
	}
	if st.Label != "" {
		fields = append(fields, "label")
	}
	if st.LocalPart != "" {
		fields = append(fields, "localPart")
	}
	if st.DisplayName != "" {
		fields = append(fields, "displayName")
	}
	if st.QuotaBytes != 0 {
		fields = append(fields, "quotaBytes")
	}
	if st.Mailbox != "" {
		fields = append(fields, "mailbox")
	}
	if st.Status != "" {
		fields = append(fields, "status")
	}
	if st.Agent != "" {
		fields = append(fields, "agent")
	}
	if st.Mentor != "" {
		fields = append(fields, "mentor")
	}
	if st.Token != "" {
		fields = append(fields, "token")
	}
	if st.TimeoutSeconds != 0 {
		fields = append(fields, "timeoutSeconds")
	}
	return fields
}

var stepAllowedFields = map[string]map[string]bool{
	OpCreateAccount:        setOf("key", "username", "realm", "actorKind", "role", "status", "mustChangePassword", "password", "capabilities", "attributes", "email", "displayName"),
	OpGrantCapability:      setOf("account", "capability", "expiresInDays"),
	OpRevokeCapability:     setOf("account", "capability"),
	OpSetAttribute:         setOf("account", "attributeKey", "value"),
	OpCreateAPIToken:       setOf("account", "label", "name", "scopes", "expiresInDays"),
	OpCreateMailbox:        setOf("account", "label", "localPart", "displayName", "quotaBytes"),
	OpUpdateMailbox:        setOf("mailbox", "displayName", "quotaBytes"),
	OpSetMailboxStatus:     setOf("mailbox", "status"),
	OpAttachAgent:          setOf("agent", "mentor", "expiresInDays", "label"),
	OpIssueAttachmentToken: setOf("agent", "mentor", "scopes", "expiresInDays", "label"),
	OpReconcileMail:        setOf("timeoutSeconds"),
	OpRevokeAPIToken:       setOf("account", "token"),
	OpRevokeAttachment:     setOf("agent", "mentor"),
}

func setOf(names ...string) map[string]bool {
	out := make(map[string]bool, len(names))
	for _, n := range names {
		out[n] = true
	}
	return out
}

func validateStep(st *Step, index, declaredAccounts int) *apierr.Error {
	loc := "body.steps[" + itoa(index) + "]"
	allowed, ok := stepAllowedFields[st.Op]
	if !ok {
		return validationErr("不支持的步骤操作："+st.Op, loc+".op")
	}
	for _, field := range stepFieldSet(st) {
		if !allowed[field] {
			return validationErr("字段 "+field+" 不适用于步骤 "+st.Op, loc+"."+field)
		}
	}
	switch st.Op {
	case OpCreateAccount:
		if !handleKeyPattern.MatchString(st.Key) {
			return validationErr("账号 key 须为 1–32 位字母/数字/下划线/连字符", loc+".key")
		}
		spec := AccountSpec{
			Key: st.Key, Username: st.Username, DisplayName: st.DisplayName, Realm: st.Realm,
			ActorKind: st.ActorKind, Role: st.Role, Status: st.Status,
			MustChangePassword: st.MustChangePassword, Password: st.Password,
			Capabilities: st.Capabilities, Attributes: st.Attributes, Email: st.Email,
		}
		return validateAccountSpec(&spec, loc)
	case OpGrantCapability:
		if st.Account == "" || st.Capability == "" {
			return validationErr("grant_capability 需要 account 与 capability", loc)
		}
		if st.ExpiresInDays != nil && (*st.ExpiresInDays < 1 || *st.ExpiresInDays > 3650) {
			return validationErr("expiresInDays 须在 1–3650 之间", loc+".expiresInDays")
		}
	case OpRevokeCapability:
		if st.Account == "" || st.Capability == "" {
			return validationErr("revoke_capability 需要 account 与 capability", loc)
		}
	case OpSetAttribute:
		if st.Account == "" {
			return validationErr("set_attribute 需要 account", loc+".account")
		}
		if apiErr := validateAttributeShape(st.AttributeKey, st.Value, loc+".value"); apiErr != nil {
			return apiErr
		}
	case OpCreateAPIToken:
		if st.Account == "" {
			return validationErr("create_api_token 需要 account", loc+".account")
		}
		if len(st.Name) > 64 {
			return validationErr("令牌名称过长（最长 64 字符）", loc+".name")
		}
		if apiErr := validateScopeWhitelist(st.Scopes, loc+".scopes"); apiErr != nil {
			return apiErr
		}
		if st.ExpiresInDays != nil && (*st.ExpiresInDays < 1 || *st.ExpiresInDays > 90) {
			return validationErr("expiresInDays 须在 1–90 之间", loc+".expiresInDays")
		}
	case OpCreateMailbox:
		if st.Account == "" {
			return validationErr("create_mailbox 需要 account", loc+".account")
		}
		if st.QuotaBytes < 0 {
			return validationErr("quotaBytes 不能为负", loc+".quotaBytes")
		}
		if utf8.RuneCountInString(st.DisplayName) > 64 {
			return validationErr("邮箱展示名过长（最长 64 字符）", loc+".displayName")
		}
	case OpUpdateMailbox:
		if st.Mailbox == "" {
			return validationErr("update_mailbox 需要 mailbox", loc+".mailbox")
		}
		if st.DisplayName == "" && st.QuotaBytes == 0 {
			return validationErr("update_mailbox 需要 displayName 或 quotaBytes", loc)
		}
		if st.DisplayName != "" && utf8.RuneCountInString(st.DisplayName) > 64 {
			return validationErr("邮箱展示名过长（最长 64 字符）", loc+".displayName")
		}
		if st.QuotaBytes < 0 {
			return validationErr("quotaBytes 不能为负", loc+".quotaBytes")
		}
	case OpSetMailboxStatus:
		if st.Mailbox == "" {
			return validationErr("set_mailbox_status 需要 mailbox", loc+".mailbox")
		}
		if st.Status != "suspended" && st.Status != "active" {
			return validationErr("status 只支持 suspended 或 active", loc+".status")
		}
	case OpAttachAgent:
		if st.Agent == "" || st.Mentor == "" {
			return validationErr("attach_agent 需要 agent 与 mentor", loc)
		}
		if st.Agent == st.Mentor {
			return validationErr("不能把 AI 员工挂靠给它自己", loc+".mentor")
		}
		if st.ExpiresInDays != nil && (*st.ExpiresInDays < 1 || *st.ExpiresInDays > 3650) {
			return validationErr("expiresInDays 须在 1–3650 之间", loc+".expiresInDays")
		}
	case OpIssueAttachmentToken:
		if st.Agent == "" || st.Mentor == "" {
			return validationErr("issue_attachment_token 需要 agent 与 mentor", loc)
		}
		if apiErr := validateScopeWhitelist(st.Scopes, loc+".scopes"); apiErr != nil {
			return apiErr
		}
		if st.ExpiresInDays != nil && (*st.ExpiresInDays < 1 || *st.ExpiresInDays > 90) {
			return validationErr("expiresInDays 须在 1–90 之间", loc+".expiresInDays")
		}
	case OpReconcileMail:
		if st.TimeoutSeconds != 0 && (st.TimeoutSeconds < 1 || st.TimeoutSeconds > 300) {
			return validationErr("timeoutSeconds 须在 1–300 之间", loc+".timeoutSeconds")
		}
	case OpRevokeAPIToken:
		if st.Account == "" || st.Token == "" {
			return validationErr("revoke_api_token 需要 account 与 token（句柄 label）", loc)
		}
	case OpRevokeAttachment:
		if st.Agent == "" || st.Mentor == "" {
			return validationErr("revoke_attachment 需要 agent 与 mentor", loc)
		}
	}
	_ = declaredAccounts
	return nil
}

func validateScopeWhitelist(scopes []string, loc string) *apierr.Error {
	for i, scope := range scopes {
		if !tokenScopeSet[scope] {
			return validationErr("scope 不在白名单："+scope, loc+"["+itoa(i)+"]")
		}
	}
	return nil
}

// Redacted returns a copy of the scenario safe to persist in
// test_fixture_runs.spec: every explicit Password is cleared so a caller's
// plaintext can never land in the database.
func (s *Scenario) Redacted() Scenario {
	out := *s
	out.Accounts = make([]AccountSpec, len(s.Accounts))
	for i, spec := range s.Accounts {
		spec.Password = nil
		out.Accounts[i] = spec
	}
	out.Steps = make([]Step, len(s.Steps))
	for i, step := range s.Steps {
		step.Password = nil
		out.Steps[i] = step
	}
	return out
}

// EffectiveTTLMinutes resolves the run TTL: the scenario's ttlMinutes when set,
// otherwise the caller-provided default (service config, clamped to range).
func (s *Scenario) EffectiveTTLMinutes(defaultMinutes int) int {
	if s != nil && s.TTLMinutes > 0 {
		if s.TTLMinutes > MaxTTLMinutes {
			return MaxTTLMinutes
		}
		if s.TTLMinutes < MinTTLMinutes {
			return MinTTLMinutes
		}
		return s.TTLMinutes
	}
	if defaultMinutes < MinTTLMinutes {
		return 60
	}
	if defaultMinutes > MaxTTLMinutes {
		return MaxTTLMinutes
	}
	return defaultMinutes
}

// AutoCleanupEnabled resolves the autoCleanup flag (default true).
func (s *Scenario) AutoCleanupEnabled() bool {
	if s == nil || s.AutoCleanup == nil {
		return true
	}
	return *s.AutoCleanup
}

func itoa(n int) string {
	// small non-negative integer to decimal without strconv import noise
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	neg := n < 0
	if neg {
		n = -n
	}
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}

func expireAt(now time.Time, days int) time.Time {
	return now.Add(time.Duration(days) * 24 * time.Hour)
}
