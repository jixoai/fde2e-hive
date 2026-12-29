package config

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
}

func TestLoadMissingFileUsesDefaults(t *testing.T) {
	cfg, err := Load(filepath.Join(t.TempDir(), "missing.toml"))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got := cfg.DefaultProfileName(); got != "default" {
		t.Fatalf("DefaultProfileName = %q, want default", got)
	}
	origin, err := cfg.ResolveOrigin("default", "", "")
	if err != nil {
		t.Fatalf("ResolveOrigin: %v", err)
	}
	if origin != DefaultOrigin {
		t.Fatalf("ResolveOrigin = %q, want %q", origin, DefaultOrigin)
	}
}

func TestProfilePrecedence(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	writeFile(t, path, `default_profile = "staging"

[profiles.default]
origin = "https://hive.example.com"

[profiles.staging]
origin = "https://staging.example.com"
`)
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	cases := []struct {
		name     string
		flag     string
		env      string
		expected string
	}{
		{"default from config", "", "", "staging"},
		{"env over config", "", "acme", "acme"},
		{"flag over env", "prod", "acme", "prod"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := cfg.ResolveProfile(tc.flag, tc.env)
			if err != nil {
				t.Fatalf("ResolveProfile: %v", err)
			}
			if got != tc.expected {
				t.Fatalf("ResolveProfile = %q, want %q", got, tc.expected)
			}
		})
	}
}

func TestProfilePrecedenceEmptyConfig(t *testing.T) {
	cfg := &Config{raw: map[string]any{}}
	got, err := cfg.ResolveProfile("", "")
	if err != nil || got != "default" {
		t.Fatalf("ResolveProfile = (%q, %v), want default", got, err)
	}
}

func TestOriginPrecedenceAndNormalization(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	writeFile(t, path, `default_profile = "default"

[profiles.default]
origin = "https://profile.example.com/"
`)
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	cases := []struct {
		name     string
		flag     string
		env      string
		expected string
	}{
		{"profile origin", "", "", "https://profile.example.com"},
		{"env over profile", "", "https://env.example.com/", "https://env.example.com"},
		{"flag over env", "https://flag.example.com", "https://env.example.com", "https://flag.example.com"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := cfg.ResolveOrigin("default", tc.flag, tc.env)
			if err != nil {
				t.Fatalf("ResolveOrigin: %v", err)
			}
			if got != tc.expected {
				t.Fatalf("ResolveOrigin = %q, want %q", got, tc.expected)
			}
		})
	}
}

func TestOriginRejectsInvalidValues(t *testing.T) {
	cfg := &Config{raw: map[string]any{}}
	for _, value := range []string{"ftp://example.com", "https://userinfo@example.com", "https://example.com/?x=1", "not-a-url"} {
		if _, err := cfg.ResolveOrigin("default", value, ""); err == nil {
			t.Errorf("ResolveOrigin(%q) accepted invalid origin", value)
		}
	}
}

func TestSetPreservesUnknownKeysAndWritesBack(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	writeFile(t, path, `# user comment
default_profile = "default"
custom_key = "custom-value"

[profiles.default]
origin = "https://hive.example.com"
future_option = 42

[unknown_table]
enabled = true
`)
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if err := cfg.Set("profiles.acme.origin", "https://hive.acme.example/"); err != nil {
		t.Fatalf("Set: %v", err)
	}
	if err := cfg.Set("profiles.acme.timeout", "45s"); err != nil {
		t.Fatalf("Set timeout: %v", err)
	}
	if err := cfg.Save(); err != nil {
		t.Fatalf("Save: %v", err)
	}

	reloaded, err := Load(path)
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	if got := reloaded.Profile("acme").Origin; got != "https://hive.acme.example" {
		t.Fatalf("acme origin = %q", got)
	}
	if got := reloaded.Profile("acme").Timeout; got != "45s" {
		t.Fatalf("acme timeout = %q", got)
	}
	raw := reloaded.Raw()
	if raw["custom_key"] != "custom-value" {
		t.Fatalf("custom_key lost: %#v", raw["custom_key"])
	}
	unknown, ok := raw["unknown_table"].(map[string]any)
	if !ok || unknown["enabled"] != true {
		t.Fatalf("unknown_table lost: %#v", raw["unknown_table"])
	}
	defaultProfile, ok := raw["profiles"].(map[string]any)["default"].(map[string]any)
	if !ok || defaultProfile["origin"] != "https://hive.example.com" {
		t.Fatalf("default profile damaged: %#v", defaultProfile)
	}
	if defaultProfile["future_option"] != int64(42) {
		t.Fatalf("future_option = %#v", defaultProfile["future_option"])
	}
	if strings.Contains(string(mustRead(t, path)), "# user comment") {
		t.Fatalf("comments should not survive the round trip (documented limitation)")
	}
}

func TestSetRejectsInvalidKeys(t *testing.T) {
	cfg := &Config{raw: map[string]any{}}
	cases := [][2]string{
		{"profiles", "https://x"},
		{"profiles.acme", "https://x"},
		{"profiles.bad.name.origin", "https://x"},
		{"profiles.acme.origin", "ftp://x"},
		{"profiles.acme.output", "xml"},
		{"profiles.acme.timeout", "soon"},
		{"default_profile", "bad name"},
		{"output", "csv"},
	}
	for _, tc := range cases {
		if err := cfg.Set(tc[0], tc[1]); err == nil {
			t.Errorf("Set(%q, %q) accepted an invalid value", tc[0], tc[1])
		}
	}
}

func TestGetEffectiveValues(t *testing.T) {
	cfg := &Config{raw: map[string]any{
		"profiles": map[string]any{
			"acme": map[string]any{"timeout": "10s"},
		},
	}}
	cases := []struct {
		key      string
		expected string
		found    bool
	}{
		{"default_profile", "default", true},
		{"profiles.acme.origin", DefaultOrigin, true},
		{"profiles.acme.timeout", "10s", true},
		{"profiles.missing.origin", "", false},
	}
	for _, tc := range cases {
		value, found, err := cfg.Get(tc.key)
		if err != nil {
			t.Fatalf("Get(%q): %v", tc.key, err)
		}
		if found != tc.found || value != tc.expected {
			t.Errorf("Get(%q) = (%q, %v), want (%q, %v)", tc.key, value, found, tc.expected, tc.found)
		}
	}
	if _, _, err := cfg.Get("profiles"); err == nil {
		t.Fatal("Get(table) should return an error")
	}
}

func TestSavePermissions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX modes are not meaningful on Windows")
	}
	path := filepath.Join(t.TempDir(), "nested", "config.toml")
	cfg := &Config{Path: path, raw: map[string]any{}}
	if err := cfg.Set("default_profile", "default"); err != nil {
		t.Fatalf("Set: %v", err)
	}
	if err := cfg.Save(); err != nil {
		t.Fatalf("Save: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if mode := info.Mode().Perm(); mode != 0o600 {
		t.Fatalf("config mode = %o, want 600", mode)
	}
	dirInfo, err := os.Stat(filepath.Dir(path))
	if err != nil {
		t.Fatalf("stat dir: %v", err)
	}
	if mode := dirInfo.Mode().Perm(); mode != 0o700 {
		t.Fatalf("config dir mode = %o, want 700", mode)
	}
}

func TestResolveTimeout(t *testing.T) {
	cfg := &Config{raw: map[string]any{
		"timeout": "45s",
		"profiles": map[string]any{
			"acme": map[string]any{"timeout": "10s"},
		},
	}}
	if got, err := cfg.ResolveTimeout("acme", time.Minute); err != nil || got != 10*time.Second {
		t.Fatalf("acme timeout = (%v, %v), want 10s", got, err)
	}
	if got, err := cfg.ResolveTimeout("default", time.Minute); err != nil || got != 45*time.Second {
		t.Fatalf("default timeout = (%v, %v), want 45s", got, err)
	}
	cfg.raw["timeout"] = "nope"
	if _, err := cfg.ResolveTimeout("default", time.Minute); err == nil {
		t.Fatal("invalid timeout accepted")
	}
}

func TestEntriesAreSorted(t *testing.T) {
	cfg := &Config{raw: map[string]any{
		"profiles": map[string]any{
			"zeta":  map[string]any{"origin": "https://z.example.com"},
			"alpha": map[string]any{"origin": "https://a.example.com"},
		},
	}}
	entries := cfg.Entries()
	for i := 1; i < len(entries); i++ {
		if entries[i-1].Key >= entries[i].Key {
			t.Fatalf("entries not sorted: %q >= %q", entries[i-1].Key, entries[i].Key)
		}
	}
}

func mustRead(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	return data
}

func TestAccountsOriginDefaultsAndPrecedence(t *testing.T) {
	cfg := &Config{raw: map[string]any{}}
	got, err := cfg.ResolveAccountsOrigin("default", "", "", "")
	if err != nil || got != DefaultAccountsOrigin {
		t.Fatalf("default accounts origin = (%q, %v), want %q", got, err, DefaultAccountsOrigin)
	}

	path := filepath.Join(t.TempDir(), "config.toml")
	writeFile(t, path, `default_profile = "default"

[profiles.default]
origin = "https://hive.example.com/"
accounts_origin = "https://profile-accounts.example.com/"
`)
	loaded, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	cases := []struct {
		name     string
		flag     string
		hiveEnv  string
		env      string
		expected string
	}{
		{"profile accounts_origin", "", "", "", "https://profile-accounts.example.com"},
		{"ACCOUNTS_ORIGIN over profile", "", "", "https://env-accounts.example.com/", "https://env-accounts.example.com"},
		{"HIVE_ACCOUNTS_ORIGIN over ACCOUNTS_ORIGIN", "", "https://hive-env.example.com", "https://env.example.com", "https://hive-env.example.com"},
		{"flag over env", "https://flag-accounts.example.com/", "https://hive-env.example.com", "https://env.example.com", "https://flag-accounts.example.com"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := loaded.ResolveAccountsOrigin("default", tc.flag, tc.hiveEnv, tc.env)
			if err != nil {
				t.Fatalf("ResolveAccountsOrigin: %v", err)
			}
			if got != tc.expected {
				t.Fatalf("ResolveAccountsOrigin = %q, want %q", got, tc.expected)
			}
		})
	}
	if _, err := loaded.ResolveAccountsOrigin("default", "ftp://bad", "", ""); err == nil {
		t.Fatal("invalid accounts origin accepted")
	}

	if err := loaded.Set("profiles.acme.accounts_origin", "https://accounts.acme.example/"); err != nil {
		t.Fatalf("Set accounts_origin: %v", err)
	}
	if got := loaded.Profile("acme").AccountsOrigin; got != "https://accounts.acme.example" {
		t.Fatalf("acme accounts_origin = %q", got)
	}
	if err := loaded.Set("profiles.acme.accounts_origin", "not-a-url"); err == nil {
		t.Fatal("Set accepted invalid accounts_origin")
	}
}

func TestEffectiveIncludesAccountsOriginDefault(t *testing.T) {
	cfg := &Config{raw: map[string]any{}}
	profiles, ok := cfg.Effective()["profiles"].(map[string]any)
	if !ok {
		t.Fatal("Effective missing profiles")
	}
	def, ok := profiles[DefaultProfile].(map[string]any)
	if !ok {
		t.Fatal("Effective missing default profile")
	}
	if def["origin"] != DefaultOrigin || def["accounts_origin"] != DefaultAccountsOrigin {
		t.Fatalf("default profile effective = %#v", def)
	}
	value, found, err := cfg.Get("profiles.default.accounts_origin")
	if err != nil || !found || value != DefaultAccountsOrigin {
		t.Fatalf("Get profiles.default.accounts_origin = (%q, %v, %v)", value, found, err)
	}
}
