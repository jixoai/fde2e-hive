package cmd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestConfigCommands(t *testing.T) {
	app := testApp(t, newNotFoundServer(t))
	configPath := filepath.Join(t.TempDir(), "hive", "config.toml")
	args := func(extra ...string) []string {
		return append([]string{"--config", configPath}, extra...)
	}

	code, stdout, stderr := runCLI(t, app, "", args("config", "path")...)
	if code != 0 {
		t.Fatalf("config path exit = %d\nstderr=%s", code, stderr)
	}
	if strings.TrimSpace(stdout) != configPath {
		t.Fatalf("config path = %q, want %q", strings.TrimSpace(stdout), configPath)
	}

	code, _, stderr = runCLI(t, app, "", args("config", "set", "profiles.acme.origin", "https://hive.acme.example/")...)
	if code != 0 {
		t.Fatalf("config set exit = %d\nstderr=%s", code, stderr)
	}
	code, _, stderr = runCLI(t, app, "", args("config", "set", "default_profile", "acme")...)
	if code != 0 {
		t.Fatalf("config set default_profile exit = %d\nstderr=%s", code, stderr)
	}

	code, stdout, _ = runCLI(t, app, "", args("config", "get", "profiles.acme.origin")...)
	if code != 0 || strings.TrimSpace(stdout) != "https://hive.acme.example" {
		t.Fatalf("config get = %q (exit %d)", stdout, code)
	}
	code, stdout, _ = runCLI(t, app, "", args("config", "get", "default_profile")...)
	if code != 0 || strings.TrimSpace(stdout) != "acme" {
		t.Fatalf("default_profile = %q (exit %d)", stdout, code)
	}

	code, stdout, _ = runCLI(t, app, "", args("config", "list", "-o", "json")...)
	if code != 0 {
		t.Fatalf("config list json exit = %d", code)
	}
	var listed map[string]any
	if err := json.Unmarshal([]byte(stdout), &listed); err != nil {
		t.Fatalf("config list json: %v\n%s", err, stdout)
	}
	profiles := listed["profiles"].(map[string]any)
	acme := profiles["acme"].(map[string]any)
	if acme["origin"] != "https://hive.acme.example" {
		t.Fatalf("listed acme = %#v", acme)
	}
	if listed["default_profile"] != "acme" {
		t.Fatalf("listed default_profile = %#v", listed["default_profile"])
	}

	info, err := os.Stat(configPath)
	if err != nil {
		t.Fatalf("stat config: %v", err)
	}
	if mode := info.Mode().Perm(); mode != 0o600 {
		t.Fatalf("config mode = %o, want 600", mode)
	}
}

func TestConfigListIncludesEffectiveDefaults(t *testing.T) {
	app := testApp(t, newNotFoundServer(t))
	configPath := filepath.Join(t.TempDir(), "config.toml")
	code, stdout, stderr := runCLI(t, app, "", "--config", configPath, "config", "list")
	if code != 0 {
		t.Fatalf("exit = %d\nstderr=%s", code, stderr)
	}
	if !strings.Contains(stdout, "default_profile = default") {
		t.Fatalf("missing default_profile:\n%s", stdout)
	}
	if !strings.Contains(stdout, "profiles.default.origin = https://hive.fde2e.com") {
		t.Fatalf("missing built-in origin:\n%s", stdout)
	}
	if !strings.Contains(stdout, "profiles.default.accounts_origin = https://accounts.fde2e.com") {
		t.Fatalf("missing built-in accounts_origin:\n%s", stdout)
	}
}

func TestConfigCommandUsageErrors(t *testing.T) {
	app := testApp(t, newNotFoundServer(t))
	configPath := filepath.Join(t.TempDir(), "config.toml")
	cases := [][]string{
		{"--config", configPath, "config", "get"},
		{"--config", configPath, "config", "set", "profiles.acme.origin", "ftp://bad"},
		{"--config", configPath, "config", "set", "profiles", "x"},
		{"--config", configPath, "config", "list", "-o", "xml"},
	}
	for _, args := range cases {
		code, _, _ := runCLI(t, app, "", args...)
		if code != 2 {
			t.Errorf("%v exit = %d, want 2", args, code)
		}
	}
}

func TestConfigGetMissingKey(t *testing.T) {
	app := testApp(t, newNotFoundServer(t))
	configPath := filepath.Join(t.TempDir(), "config.toml")
	code, _, stderr := runCLI(t, app, "", "--config", configPath, "config", "get", "profiles.missing.origin")
	if code != 1 {
		t.Fatalf("exit = %d, want 1", code)
	}
	if !strings.Contains(stderr, "配置键不存在") {
		t.Fatalf("stderr = %s", stderr)
	}
}
