package main

import (
	"strings"
	"testing"
)

func lookupFrom(values map[string]string) func(string) (string, bool) {
	return func(key string) (string, bool) {
		v, ok := values[key]
		return v, ok
	}
}

func TestResolveAdminEnvPrefersContractKeys(t *testing.T) {
	env, err := resolveAdminEnv(lookupFrom(map[string]string{
		"HIVE_ADMIN_USERNAME":     " hiveowner ",
		"HIVE_ADMIN_PASSWORD":     "contract-password-1",
		"HIVE_ADMIN_DISPLAY_NAME": "Hive Owner",
		"ADMIN_USERNAME":          "legacy",
		"ADMIN_PASSWORD":          "legacy-password-1",
		"ADMIN_DISPLAY_NAME":      "Legacy",
	}))
	if err != nil {
		t.Fatalf("resolveAdminEnv() error = %v", err)
	}
	if env.Username != "hiveowner" {
		t.Errorf("Username = %q, want trimmed hiveowner", env.Username)
	}
	if env.Password != "contract-password-1" {
		t.Error("Password did not prefer HIVE_ADMIN_PASSWORD")
	}
	if env.DisplayName != "Hive Owner" {
		t.Errorf("DisplayName = %q, want Hive Owner", env.DisplayName)
	}
}

func TestResolveAdminEnvFallsBackToLegacyKeys(t *testing.T) {
	env, err := resolveAdminEnv(lookupFrom(map[string]string{
		"ADMIN_USERNAME":     "legacy",
		"ADMIN_PASSWORD":     "legacy-password-1",
		"ADMIN_DISPLAY_NAME": "Legacy Admin",
	}))
	if err != nil {
		t.Fatalf("resolveAdminEnv() error = %v", err)
	}
	if env.Username != "legacy" || env.Password != "legacy-password-1" || env.DisplayName != "Legacy Admin" {
		t.Errorf("resolved env = %+v, want legacy values", env)
	}
}

func TestResolveAdminEnvRequiresUsernameAndPassword(t *testing.T) {
	tests := []struct {
		name   string
		values map[string]string
		want   string
	}{
		{name: "missing both", values: map[string]string{}, want: "HIVE_ADMIN_USERNAME"},
		{name: "missing password", values: map[string]string{"HIVE_ADMIN_USERNAME": "hiveowner"}, want: "HIVE_ADMIN_PASSWORD"},
		{name: "blank username falls through", values: map[string]string{"HIVE_ADMIN_USERNAME": "  ", "HIVE_ADMIN_PASSWORD": "password-1234"}, want: "HIVE_ADMIN_USERNAME"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := resolveAdminEnv(lookupFrom(tt.values))
			if err == nil {
				t.Fatal("resolveAdminEnv() error = nil, want error")
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %q, want substring %q", err, tt.want)
			}
		})
	}
}
