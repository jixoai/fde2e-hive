// Package config implements ~/.hive/config.toml: multi-profile origins, the
// default output format and request timeout.
//
// The file is decoded into a generic map so unknown keys survive a
// `hive config set` round trip. Comments are not preserved (the TOML library
// does not expose them); key order is deterministic (sorted by the encoder).
package config

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
)

const (
	// DefaultProfile is used when nothing else selects a profile.
	DefaultProfile = "default"
	// DefaultOrigin is the hosted FDE2E Hive API deployment.
	DefaultOrigin = "https://hive.fde2e.com"
	// DefaultAccountsOrigin is the unified FDE2E login center (accounts
	// domain): browser authorization pages, CLI token exchange and OIDC.
	DefaultAccountsOrigin = "https://accounts.fde2e.com"
	// DirName is the per-user CLI state directory.
	DirName = ".hive"
	// FileName is the configuration file inside DirName.
	FileName = "config.toml"
)

// Output formats accepted by -o / config keys.
const (
	OutputTable = "table"
	OutputJSON  = "json"
	OutputYAML  = "yaml"
)

var profileNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)

// ValidateProfileName rejects names that cannot be represented as a single
// config key segment (and would be ambiguous in `config set profiles.<name>.*`).
func ValidateProfileName(name string) error {
	if !profileNamePattern.MatchString(name) {
		return fmt.Errorf("profile 名称非法（只允许字母、数字、下划线和连字符，1-64 位）：%q", name)
	}
	return nil
}

// ValidateOutput rejects unsupported output formats.
func ValidateOutput(value string) error {
	switch value {
	case OutputTable, OutputJSON, OutputYAML:
		return nil
	default:
		return fmt.Errorf("输出格式只能是 table、json 或 yaml：%q", value)
	}
}

// NormalizeOrigin validates an origin URL and removes any trailing slash.
func NormalizeOrigin(raw string) (string, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return "", fmt.Errorf("origin 不能为空")
	}
	parsed, err := parseOrigin(value)
	if err != nil {
		return "", err
	}
	return strings.TrimRight(parsed, "/"), nil
}

func parseOrigin(raw string) (string, error) {
	parsed, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("origin 不是合法 URL：%q", raw)
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return "", fmt.Errorf("origin 只支持 http/https：%q", raw)
	}
	if parsed.Host == "" {
		return "", fmt.Errorf("origin 缺少主机名：%q", raw)
	}
	if parsed.User != nil {
		return "", fmt.Errorf("origin 不能包含用户名或密码")
	}
	if parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", fmt.Errorf("origin 不能包含 query 或 fragment")
	}
	if parsed.Path != "" {
		parsed.Path = strings.TrimRight(parsed.Path, "/")
	}
	return parsed.String(), nil
}

// Profile is the typed view of one [profiles.<name>] table.
type Profile struct {
	Origin         string
	AccountsOrigin string
	Output         string
	Timeout        string
}

// Entry is one flattened `key = value` row for `config list`.
type Entry struct {
	Key   string
	Value string
}

// Config is a loaded config.toml. Mutate it through Set and persist with Save.
type Config struct {
	// Path is the absolute file path this config was loaded from.
	Path string
	raw  map[string]any
}

// Load reads path. A missing file is not an error: it yields an empty config
// whose effective values come from the built-in defaults.
func Load(path string) (*Config, error) {
	cfg := &Config{Path: path, raw: map[string]any{}}
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return cfg, nil
		}
		return nil, fmt.Errorf("读取配置文件失败（%s）：%w", path, err)
	}
	decoded := map[string]any{}
	if _, err := toml.Decode(string(data), &decoded); err != nil {
		return nil, fmt.Errorf("配置文件不是合法 TOML（%s）：%w", path, err)
	}
	if err := validateShape(decoded); err != nil {
		return nil, fmt.Errorf("配置文件结构非法（%s）：%w", path, err)
	}
	cfg.raw = decoded
	return cfg, nil
}

// DefaultPath returns the config path for a home directory.
func DefaultPath(home string) string {
	return filepath.Join(home, DirName, FileName)
}

// DefaultConfigPath resolves ~/.hive/config.toml.
func DefaultConfigPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("无法定位用户主目录：%w", err)
	}
	return DefaultPath(home), nil
}

// DefaultProfileName is the configured default profile, or "default".
func (c *Config) DefaultProfileName() string {
	if value, ok := c.raw["default_profile"].(string); ok && strings.TrimSpace(value) != "" {
		return strings.TrimSpace(value)
	}
	return DefaultProfile
}

// Profile returns the typed profile table (zero value when absent).
func (c *Config) Profile(name string) Profile {
	table := c.profileTable(name)
	return Profile{
		Origin:         stringField(table, "origin"),
		AccountsOrigin: stringField(table, "accounts_origin"),
		Output:         stringField(table, "output"),
		Timeout:        stringField(table, "timeout"),
	}
}

// ResolveProfile applies: --profile > HIVE_PROFILE > default_profile > default.
func (c *Config) ResolveProfile(flagValue, envValue string) (string, error) {
	name := strings.TrimSpace(flagValue)
	if name == "" {
		name = strings.TrimSpace(envValue)
	}
	if name == "" {
		name = c.DefaultProfileName()
	}
	if err := ValidateProfileName(name); err != nil {
		return "", err
	}
	return name, nil
}

// ResolveOrigin applies: --origin > HIVE_ORIGIN > profile.origin > built-in
// default. The result is normalized (no trailing slash).
func (c *Config) ResolveOrigin(profile, flagValue, envValue string) (string, error) {
	for _, candidate := range []string{flagValue, envValue, c.Profile(profile).Origin, DefaultOrigin} {
		if strings.TrimSpace(candidate) == "" {
			continue
		}
		return NormalizeOrigin(candidate)
	}
	return DefaultOrigin, nil
}

// ResolveAccountsOrigin applies: --accounts-origin > HIVE_ACCOUNTS_ORIGIN >
// ACCOUNTS_ORIGIN > profile.accounts_origin > built-in default. The result is
// normalized (no trailing slash).
func (c *Config) ResolveAccountsOrigin(profile, flagValue, hiveEnvValue, envValue string) (string, error) {
	for _, candidate := range []string{
		flagValue,
		hiveEnvValue,
		envValue,
		c.Profile(profile).AccountsOrigin,
		DefaultAccountsOrigin,
	} {
		if strings.TrimSpace(candidate) == "" {
			continue
		}
		return NormalizeOrigin(candidate)
	}
	return DefaultAccountsOrigin, nil
}

// ResolveOutput applies: --output > HIVE_OUTPUT > profile.output >
// top-level output > fallback.
func (c *Config) ResolveOutput(profile, flagValue, envValue, fallback string) (string, error) {
	candidates := []string{
		flagValue,
		envValue,
		c.Profile(profile).Output,
		stringField(c.raw, "output"),
		fallback,
	}
	for _, candidate := range candidates {
		value := strings.ToLower(strings.TrimSpace(candidate))
		if value == "" {
			continue
		}
		if err := ValidateOutput(value); err != nil {
			return "", err
		}
		return value, nil
	}
	return fallback, nil
}

// ResolveTimeout applies: profile.timeout > top-level timeout > fallback.
func (c *Config) ResolveTimeout(profile string, fallback time.Duration) (time.Duration, error) {
	for _, candidate := range []string{c.Profile(profile).Timeout, stringField(c.raw, "timeout")} {
		value := strings.TrimSpace(candidate)
		if value == "" {
			continue
		}
		parsed, err := time.ParseDuration(value)
		if err != nil {
			return 0, fmt.Errorf("timeout 不是合法的时长（例如 30s、2m）：%q", value)
		}
		if parsed <= 0 {
			return 0, fmt.Errorf("timeout 必须大于 0：%q", value)
		}
		return parsed, nil
	}
	return fallback, nil
}

// Get reads a flattened key from the effective configuration.
// The bool is false when the key does not exist.
func (c *Config) Get(key string) (string, bool, error) {
	parts := splitKey(key)
	if len(parts) == 0 {
		return "", false, fmt.Errorf("键不能为空")
	}
	if len(parts) == 1 && parts[0] == "default_profile" {
		return c.DefaultProfileName(), true, nil
	}

	var current any = c.Effective()
	for _, part := range parts {
		table, ok := current.(map[string]any)
		if !ok {
			return "", false, nil
		}
		next, ok := table[part]
		if !ok {
			return "", false, nil
		}
		current = next
	}
	switch value := current.(type) {
	case string:
		return value, true, nil
	case map[string]any:
		return "", false, fmt.Errorf("键 %q 是表，不是单个值", key)
	default:
		return formatScalar(value), true, nil
	}
}

// Set writes a dotted key into the raw document. Supported well-known keys are
// validated; unknown keys are stored as strings so future options and custom
// metadata survive CLI edits.
func (c *Config) Set(key, value string) error {
	parts := splitKey(key)
	if len(parts) == 0 {
		return fmt.Errorf("键不能为空")
	}
	if c.raw == nil {
		c.raw = map[string]any{}
	}

	switch {
	case len(parts) == 1 && parts[0] == "default_profile":
		if err := ValidateProfileName(value); err != nil {
			return err
		}
		c.raw["default_profile"] = value
		return nil
	case len(parts) == 1 && parts[0] == "output":
		normalized := strings.ToLower(strings.TrimSpace(value))
		if err := ValidateOutput(normalized); err != nil {
			return err
		}
		c.raw["output"] = normalized
		return nil
	case len(parts) == 1 && parts[0] == "timeout":
		if err := validateTimeout(value); err != nil {
			return err
		}
		c.raw["timeout"] = strings.TrimSpace(value)
		return nil
	case parts[0] == "profiles":
		return c.setProfileKey(parts, value)
	default:
		return setPath(c.raw, parts, value)
	}
}

func (c *Config) setProfileKey(parts []string, value string) error {
	if len(parts) != 3 {
		return fmt.Errorf("profiles 下的键必须是 profiles.<name>.<field>（收到 %q）", strings.Join(parts, "."))
	}
	name := parts[1]
	if err := ValidateProfileName(name); err != nil {
		return err
	}
	field := parts[2]
	normalized := strings.TrimSpace(value)
	switch field {
	case "origin", "accounts_origin":
		origin, err := NormalizeOrigin(value)
		if err != nil {
			return err
		}
		normalized = origin
	case "output":
		normalized = strings.ToLower(normalized)
		if err := ValidateOutput(normalized); err != nil {
			return err
		}
	case "timeout":
		if err := validateTimeout(value); err != nil {
			return err
		}
	}

	profiles, err := ensureTable(c.raw, "profiles")
	if err != nil {
		return err
	}
	table, err := ensureTable(profiles, name)
	if err != nil {
		return err
	}
	table[field] = normalized
	return nil
}

func validateTimeout(value string) error {
	parsed, err := time.ParseDuration(strings.TrimSpace(value))
	if err != nil {
		return fmt.Errorf("timeout 不是合法的时长（例如 30s、2m）：%q", value)
	}
	if parsed <= 0 {
		return fmt.Errorf("timeout 必须大于 0：%q", value)
	}
	return nil
}

// Save writes the document atomically (0600 file, 0700 directory).
func (c *Config) Save() error {
	if c.Path == "" {
		return fmt.Errorf("配置路径为空")
	}
	dir := filepath.Dir(c.Path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("创建配置目录失败（%s）：%w", dir, err)
	}
	if err := os.Chmod(dir, 0o700); err != nil && !os.IsPermission(err) {
		return fmt.Errorf("设置配置目录权限失败（%s）：%w", dir, err)
	}

	var buf bytes.Buffer
	encoder := toml.NewEncoder(&buf)
	if err := encoder.Encode(c.raw); err != nil {
		return fmt.Errorf("编码配置失败：%w", err)
	}

	tmp, err := os.CreateTemp(dir, ".config-*.tmp")
	if err != nil {
		return fmt.Errorf("创建临时配置文件失败：%w", err)
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("设置配置权限失败：%w", err)
	}
	if _, err := tmp.Write(buf.Bytes()); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("写入配置失败：%w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("同步配置失败：%w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("关闭临时配置失败：%w", err)
	}
	if err := os.Rename(tmpName, c.Path); err != nil {
		return fmt.Errorf("替换配置失败（%s）：%w", c.Path, err)
	}
	return nil
}

// Entries returns the effective configuration as sorted flattened key/value
// rows. Built-in defaults (default_profile, profile origins) are included so
// `config list` explains what the CLI would actually use.
func (c *Config) Entries() []Entry {
	flattened := map[string]string{}
	flattenMap("", c.Effective(), flattened)
	keys := make([]string, 0, len(flattened))
	for key := range flattened {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	entries := make([]Entry, 0, len(keys))
	for _, key := range keys {
		entries = append(entries, Entry{Key: key, Value: flattened[key]})
	}
	return entries
}

// Effective returns a deep copy of the raw document with built-in defaults
// merged in: default_profile always exists, and every configured profile
// reports its effective origin.
func (c *Config) Effective() map[string]any {
	out := deepCopy(c.raw).(map[string]any)
	if _, ok := out["default_profile"]; !ok {
		out["default_profile"] = DefaultProfile
	}
	profiles, ok := out["profiles"].(map[string]any)
	if !ok || len(profiles) == 0 {
		out["profiles"] = map[string]any{
			DefaultProfile: map[string]any{
				"origin":          DefaultOrigin,
				"accounts_origin": DefaultAccountsOrigin,
			},
		}
		return out
	}
	for _, value := range profiles {
		table, ok := value.(map[string]any)
		if !ok {
			continue
		}
		if _, ok := table["origin"]; !ok {
			table["origin"] = DefaultOrigin
		}
		if _, ok := table["accounts_origin"]; !ok {
			table["accounts_origin"] = DefaultAccountsOrigin
		}
	}
	return out
}

// Raw returns a deep copy of the file as written (no built-in defaults).
func (c *Config) Raw() map[string]any {
	return deepCopy(c.raw).(map[string]any)
}

func (c *Config) profileTable(name string) map[string]any {
	profiles, ok := c.raw["profiles"].(map[string]any)
	if !ok {
		return nil
	}
	table, ok := profiles[name].(map[string]any)
	if !ok {
		return nil
	}
	return table
}

func validateShape(doc map[string]any) error {
	if value, ok := doc["default_profile"]; ok {
		if _, ok := value.(string); !ok {
			return fmt.Errorf("default_profile 必须是字符串")
		}
	}
	if value, ok := doc["output"]; ok {
		if _, ok := value.(string); !ok {
			return fmt.Errorf("output 必须是字符串")
		}
	}
	if value, ok := doc["timeout"]; ok {
		if _, ok := value.(string); !ok {
			return fmt.Errorf("timeout 必须是字符串")
		}
	}
	value, ok := doc["profiles"]
	if !ok {
		return nil
	}
	profiles, ok := value.(map[string]any)
	if !ok {
		return fmt.Errorf("profiles 必须是表")
	}
	for name, raw := range profiles {
		table, ok := raw.(map[string]any)
		if !ok {
			return fmt.Errorf("profiles.%s 必须是表", name)
		}
		for _, field := range []string{"origin", "accounts_origin", "output", "timeout"} {
			if fieldValue, ok := table[field]; ok {
				if _, ok := fieldValue.(string); !ok {
					return fmt.Errorf("profiles.%s.%s 必须是字符串", name, field)
				}
			}
		}
	}
	return nil
}

func stringField(table map[string]any, key string) string {
	if table == nil {
		return ""
	}
	value, _ := table[key].(string)
	return value
}

func ensureTable(parent map[string]any, key string) (map[string]any, error) {
	if existing, ok := parent[key]; ok {
		table, ok := existing.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("键 %q 已存在且不是表", key)
		}
		return table, nil
	}
	table := map[string]any{}
	parent[key] = table
	return table, nil
}

func setPath(root map[string]any, parts []string, value string) error {
	current := root
	for i, part := range parts {
		if part == "" {
			return fmt.Errorf("键包含空段：%q", strings.Join(parts, "."))
		}
		if i == len(parts)-1 {
			current[part] = value
			return nil
		}
		next, err := ensureTable(current, part)
		if err != nil {
			return err
		}
		current = next
	}
	return nil
}

// Unset removes a dotted key. It reports found=false when the key (or one of
// its parents) is absent, so callers can distinguish "removed" from "no-op".
// Empty parent tables left behind by the removal are pruned to keep the file
// tidy, but a table holding any other key is preserved untouched.
func (c *Config) Unset(key string) (found bool, err error) {
	parts := splitKey(key)
	if len(parts) == 0 {
		return false, fmt.Errorf("键不能为空")
	}
	if c.raw == nil {
		return false, nil
	}
	parents := make([]map[string]any, 0, len(parts))
	current := c.raw
	for _, part := range parts[:len(parts)-1] {
		next, ok := current[part].(map[string]any)
		if !ok {
			return false, nil
		}
		parents = append(parents, current)
		current = next
	}
	leaf := parts[len(parts)-1]
	if _, ok := current[leaf]; !ok {
		return false, nil
	}
	delete(current, leaf)
	for i := len(parts) - 2; i >= 0; i-- {
		if len(parents[i][parts[i]].(map[string]any)) != 0 {
			break
		}
		delete(parents[i], parts[i])
	}
	return true, nil
}

func splitKey(key string) []string {
	trimmed := strings.TrimSpace(key)
	if trimmed == "" {
		return nil
	}
	parts := strings.Split(trimmed, ".")
	for _, part := range parts {
		if strings.TrimSpace(part) == "" {
			return nil
		}
	}
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
	}
	return parts
}

func flattenMap(prefix string, value any, out map[string]string) {
	table, ok := value.(map[string]any)
	if !ok {
		return
	}
	for key, child := range table {
		full := key
		if prefix != "" {
			full = prefix + "." + key
		}
		if childTable, ok := child.(map[string]any); ok {
			flattenMap(full, childTable, out)
			continue
		}
		out[full] = formatScalar(child)
	}
}

func formatScalar(value any) string {
	switch typed := value.(type) {
	case nil:
		return ""
	case string:
		return typed
	case bool:
		if typed {
			return "true"
		}
		return "false"
	case int64:
		return fmt.Sprintf("%d", typed)
	case int:
		return fmt.Sprintf("%d", typed)
	case float64:
		return fmt.Sprintf("%v", typed)
	case time.Time:
		return typed.UTC().Format(time.RFC3339)
	case []any, []map[string]any, []string, []int64:
		encoded, err := json.Marshal(typed)
		if err != nil {
			return fmt.Sprintf("%v", typed)
		}
		return string(encoded)
	default:
		return fmt.Sprintf("%v", typed)
	}
}

func deepCopy(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		out := make(map[string]any, len(typed))
		for key, child := range typed {
			out[key] = deepCopy(child)
		}
		return out
	case []any:
		out := make([]any, len(typed))
		for i, child := range typed {
			out[i] = deepCopy(child)
		}
		return out
	default:
		return value
	}
}
