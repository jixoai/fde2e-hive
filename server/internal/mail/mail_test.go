package mail

import (
	"context"
	"runtime/debug"
	"testing"
)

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

func TestCalculateMemoryWarning(t *testing.T) {
	const mib = int64(1 << 20)
	cases := []struct {
		name  string
		alloc int64
		limit int64
		want  bool
	}{
		{"well below limit", 10 * mib, 24 * mib, false},
		{"just below threshold", 20 * mib, 24 * mib, false}, // 85% of 24MiB = 20.4MiB
		{"at threshold", 85, 100, true},
		{"above threshold", 22 * mib, 24 * mib, true},
		{"unlimited", 1 << 30, 0, false},
		{"negative limit", 1 << 30, -1, false},
		{"zero alloc", 0, 100, false},
	}
	for _, tc := range cases {
		if got := calculateMemoryWarning(tc.alloc, tc.limit); got != tc.want {
			t.Errorf("%s: calculateMemoryWarning(%d, %d) = %v, want %v", tc.name, tc.alloc, tc.limit, got, tc.want)
		}
	}
}

func TestHealthReportsMemoryWithoutEngine(t *testing.T) {
	// Enabled=false keeps Health on the early-return path: no engine, DNS or DB
	// calls, but the runtime memory snapshot is still populated.
	svc := New(nil, Config{Enabled: false}, nil, nil)
	status := svc.Health(context.Background())
	if status.Enabled {
		t.Fatal("disabled service reported enabled")
	}
	if status.MemoryAllocBytes <= 0 {
		t.Fatalf("memoryAllocBytes = %d, want > 0", status.MemoryAllocBytes)
	}
	if status.MemorySysBytes < status.MemoryAllocBytes {
		t.Fatalf("memorySysBytes %d < memoryAllocBytes %d", status.MemorySysBytes, status.MemoryAllocBytes)
	}
	if got, want := status.MemoryLimitBytes, debug.SetMemoryLimit(-1); got != want {
		t.Fatalf("memoryLimitBytes = %d, want current soft limit %d", got, want)
	}
	if status.MemoryWarning != calculateMemoryWarning(status.MemoryAllocBytes, status.MemoryLimitBytes) {
		t.Fatalf("memoryWarning = %v, want derived value", status.MemoryWarning)
	}
}
