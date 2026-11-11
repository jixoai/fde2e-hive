package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestDurationJSON(t *testing.T) {
	type payload struct {
		Cache   *durationJSON `json:"cache"`
		Timeout *durationJSON `json:"timeout"`
	}
	var decoded payload
	if err := json.Unmarshal([]byte(`{"cache":"1s","timeout":30000}`), &decoded); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if decoded.Cache == nil || decoded.Cache.Duration != time.Second {
		t.Fatalf("cache = %+v", decoded.Cache)
	}
	if decoded.Timeout == nil || decoded.Timeout.Duration != 30*time.Second {
		t.Fatalf("timeout = %+v", decoded.Timeout)
	}
	if err := json.Unmarshal([]byte(`{"cache":"not-a-duration"}`), &decoded); err == nil {
		t.Fatal("expected an error for an invalid duration")
	}
}

func TestLoadJSONConfigStrictAndApply(t *testing.T) {
	dir := t.TempDir()
	valid := filepath.Join(dir, "site.json")
	if err := os.WriteFile(valid, []byte(`{"addr":"127.0.0.1:1","cacheTtl":"2s"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	var received siteConfigFile
	if err := loadJSONConfig(valid, func(file *siteConfigFile) error {
		received = *file
		return nil
	}); err != nil {
		t.Fatalf("loadJSONConfig: %v", err)
	}
	if received.Addr == nil || *received.Addr != "127.0.0.1:1" {
		t.Fatalf("addr = %+v", received.Addr)
	}
	if received.CacheTTL == nil || received.CacheTTL.Duration != 2*time.Second {
		t.Fatalf("cache = %+v", received.CacheTTL)
	}

	invalid := filepath.Join(dir, "bad.json")
	if err := os.WriteFile(invalid, []byte(`{"unknown":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := loadJSONConfig(invalid, func(*siteConfigFile) error { return nil }); err == nil {
		t.Fatal("unknown fields must be rejected")
	}
}

func TestParseMillisOrDuration(t *testing.T) {
	cases := map[string]time.Duration{
		"1000":  time.Second,
		"1s":    time.Second,
		"250ms": 250 * time.Millisecond,
		"2m":    2 * time.Minute,
	}
	for raw, want := range cases {
		got, err := parseMillisOrDuration(raw)
		if err != nil || got != want {
			t.Fatalf("parseMillisOrDuration(%q) = %v, %v", raw, got, err)
		}
	}
	if _, err := parseMillisOrDuration("bogus"); err == nil {
		t.Fatal("expected an error")
	}
}

func TestParseLogLevels(t *testing.T) {
	if level, err := parseLogLevelStrict("debug"); err != nil || level.String() != "DEBUG" {
		t.Fatalf("debug level = %v, %v", level, err)
	}
	if _, err := parseLogLevelStrict("verbose"); err == nil {
		t.Fatal("expected an error for an unknown level")
	}
	if _, err := parsePionLogLevel("loud"); err == nil {
		t.Fatal("expected an error for an unknown pion level")
	}
}
