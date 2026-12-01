package mail

import "testing"

func TestNormalizeLocalPart(t *testing.T) {
	valid := []string{"abc", "alice", "alice-bob", "a.b.c", "user_01", "Alice"}
	for _, raw := range valid {
		got, err := NormalizeLocalPart(raw, false)
		if err != nil {
			t.Errorf("NormalizeLocalPart(%q) error = %v", raw, err)
			continue
		}
		if got != lower(raw) {
			t.Errorf("NormalizeLocalPart(%q) = %q, want %q", raw, got, lower(raw))
		}
	}
	invalid := []string{"", "a", "ab", "-alice", "alice-", ".alice", "alice.", "alice..bob", "ali ce", "postmaster"}
	for _, raw := range invalid {
		if _, err := NormalizeLocalPart(raw, false); err == nil {
			t.Errorf("NormalizeLocalPart(%q) expected error", raw)
		}
	}
	if _, err := NormalizeLocalPart("postmaster", true); err != nil {
		t.Errorf("alias local part postmaster should be allowed: %v", err)
	}
}

func lower(s string) string {
	out := []rune(s)
	for i, r := range out {
		if r >= 'A' && r <= 'Z' {
			out[i] = r + ('a' - 'A')
		}
	}
	return string(out)
}

func TestNormalizeConfig(t *testing.T) {
	cfg := normalizeConfig(Config{})
	if cfg.Domain != "fde2e.com" || cfg.Hostname != "mail.fde2e.com" {
		t.Fatalf("defaults = %+v", cfg)
	}
	if cfg.DefaultQuotaBytes != 512<<20 || cfg.MaxQuotaBytes != 512<<20 {
		t.Fatalf("quota defaults = %d/%d", cfg.DefaultQuotaBytes, cfg.MaxQuotaBytes)
	}
	cfg = normalizeConfig(Config{Domain: "EXAMPLE.COM", DefaultQuotaBytes: 1 << 30, MaxQuotaBytes: 1 << 20})
	if cfg.Domain != "example.com" || cfg.Hostname != "mail.example.com" {
		t.Fatalf("domain defaults = %+v", cfg)
	}
	if cfg.MaxQuotaBytes < cfg.DefaultQuotaBytes {
		t.Fatalf("max quota must not be below default: %d/%d", cfg.DefaultQuotaBytes, cfg.MaxQuotaBytes)
	}
}

func TestValidateQuota(t *testing.T) {
	svc := New(nil, Config{DefaultQuotaBytes: 512 << 20, MaxQuotaBytes: 2 << 30}, nil, nil)
	if got, err := svc.ValidateQuota(0); err != nil || got != 512<<20 {
		t.Fatalf("default quota = %d, %v", got, err)
	}
	if _, err := svc.ValidateQuota(64<<20 - 1); err == nil {
		t.Fatal("below floor expected error")
	}
	if _, err := svc.ValidateQuota(2<<30 + 1); err == nil {
		t.Fatal("above max expected error")
	}
	if got, err := svc.ValidateQuota(1 << 30); err != nil || got != 1<<30 {
		t.Fatalf("valid quota = %d, %v", got, err)
	}
}

func TestGeneratePassword(t *testing.T) {
	a, err := GeneratePassword()
	if err != nil {
		t.Fatal(err)
	}
	b, err := GeneratePassword()
	if err != nil {
		t.Fatal(err)
	}
	if len(a) < 40 || a == b {
		t.Fatalf("password length/entropy looks wrong: len=%d equal=%v", len(a), a == b)
	}
}

func TestSplitAddress(t *testing.T) {
	svc := New(nil, Config{Domain: "fde2e.com"}, nil, nil)
	if local, err := svc.SplitAddress("Alice@FDE2E.com"); err != nil || local != "alice" {
		t.Fatalf("split = %q, %v", local, err)
	}
	if _, err := svc.SplitAddress("alice@example.com"); err == nil {
		t.Fatal("foreign domain expected error")
	}
}
