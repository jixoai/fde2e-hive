package mail

import (
	"context"
	"math"
	"runtime/debug"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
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

func TestNormalizeConfigDomains(t *testing.T) {
	cfg := normalizeConfig(Config{
		Domain:  "FDE2E.com",
		Domains: []string{"example.org", "FDE2E.COM", " mail.example.net "},
	})
	if got := strings.Join(cfg.Domains, ","); got != "fde2e.com,example.org,mail.example.net" {
		t.Fatalf("Domains = %q", got)
	}
	if cfg.Domain != "fde2e.com" {
		t.Fatalf("Domain = %q, want primary entry", cfg.Domain)
	}

	// A direct Config with only Domains still gets a usable primary domain.
	cfg = normalizeConfig(Config{Domains: []string{"A.example", "b.example"}})
	if cfg.Domain != "a.example" || strings.Join(cfg.Domains, ",") != "a.example,b.example" {
		t.Fatalf("domain-only config = %q / %v", cfg.Domain, cfg.Domains)
	}
	if cfg.Hostname != "mail.a.example" || cfg.AdminUser != "admin@a.example" {
		t.Fatalf("derived defaults = %q / %q", cfg.Hostname, cfg.AdminUser)
	}
}

func TestNormalizeRelaySecurity(t *testing.T) {
	cases := []struct {
		raw  string
		want string
	}{
		{"", RelaySecurityImplicit},
		{" implicit ", RelaySecurityImplicit},
		{"IMPLICIT", RelaySecurityImplicit},
		{" starttls ", RelaySecuritySTARTTLS},
		{"STARTTLS", RelaySecuritySTARTTLS},
	}
	for _, tt := range cases {
		got, err := NormalizeRelaySecurity(tt.raw)
		if err != nil || got != tt.want {
			t.Errorf("NormalizeRelaySecurity(%q) = %q, %v; want %q", tt.raw, got, err, tt.want)
		}
	}
	if _, err := NormalizeRelaySecurity("ssl"); err == nil {
		t.Fatal("NormalizeRelaySecurity(ssl) expected error")
	}
}

func TestNormalizeConfigRelaySecurity(t *testing.T) {
	if cfg := normalizeConfig(Config{}); cfg.RelaySecurity != RelaySecurityImplicit {
		t.Fatalf("default relay security = %q", cfg.RelaySecurity)
	}
	if cfg := normalizeConfig(Config{RelaySecurity: " StartTLS "}); cfg.RelaySecurity != RelaySecuritySTARTTLS {
		t.Fatalf("relay security = %q, want starttls", cfg.RelaySecurity)
	}
	// The config package rejects invalid values at startup; direct
	// constructions keep the lowercased raw value instead of silently
	// reverting to implicit.
	if cfg := normalizeConfig(Config{RelaySecurity: "SSL"}); cfg.RelaySecurity != "ssl" {
		t.Fatalf("invalid relay security = %q, want lowercased raw value", cfg.RelaySecurity)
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

// fakeDomainExecer emulates the INSERT ... ON CONFLICT DO NOTHING semantics
// of mail_domains so reconcile/insert logic can be tested without PostgreSQL.
type fakeDomainExecer struct {
	existing   map[string]bool
	inserts    []domainInsert
	statements []string
	err        error
}

type domainInsert struct {
	domain string
	active bool
}

func (f *fakeDomainExecer) Exec(_ context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	f.statements = append(f.statements, sql)
	if f.err != nil {
		return pgconn.CommandTag{}, f.err
	}
	domain, _ := args[0].(string)
	active, _ := args[1].(bool)
	if f.existing == nil {
		f.existing = map[string]bool{}
	}
	if _, ok := f.existing[domain]; !ok {
		f.existing[domain] = active
		f.inserts = append(f.inserts, domainInsert{domain: domain, active: active})
	}
	return pgconn.CommandTag{}, nil
}

func TestEnsureConfiguredDomainsInsertAndIdempotency(t *testing.T) {
	fake := &fakeDomainExecer{existing: map[string]bool{
		"fde2e.com":       true,
		"legacy.example":  true,
		"retired.example": false,
	}}
	domains := []string{"fde2e.com", "example.org"}

	for i := 0; i < 2; i++ {
		if err := ensureConfiguredDomains(context.Background(), fake, "fde2e.com", domains); err != nil {
			t.Fatalf("ensureConfiguredDomains pass %d: %v", i+1, err)
		}
	}

	if len(fake.inserts) != 1 {
		t.Fatalf("inserts = %+v, want only the additional domain once", fake.inserts)
	}
	if got := fake.inserts[0]; got != (domainInsert{domain: "example.org", active: false}) {
		t.Fatalf("additional domain insert = %+v, want inactive registry row", got)
	}
	if !fake.existing["fde2e.com"] {
		t.Fatal("primary domain must stay active")
	}
	if !fake.existing["legacy.example"] || fake.existing["retired.example"] {
		t.Fatal("operator-managed rows must not be deleted or deactivated")
	}
	if fake.existing["example.org"] {
		t.Fatal("additional domain must be inserted inactive")
	}
	for _, statement := range fake.statements {
		upper := strings.ToUpper(statement)
		if strings.Contains(upper, "UPDATE") || strings.Contains(upper, "DELETE") {
			t.Fatalf("domain reconciliation must not update/delete rows: %q", statement)
		}
	}
}

func TestEnsureConfiguredDomainsInsertsPrimaryActive(t *testing.T) {
	fake := &fakeDomainExecer{}
	if err := ensureConfiguredDomains(context.Background(), fake, "fde2e.com", []string{"fde2e.com", "example.org"}); err != nil {
		t.Fatal(err)
	}
	want := []domainInsert{
		{domain: "fde2e.com", active: true},
		{domain: "example.org", active: false},
	}
	if len(fake.inserts) != len(want) {
		t.Fatalf("inserts = %+v, want %+v", fake.inserts, want)
	}
	for i := range want {
		if fake.inserts[i] != want[i] {
			t.Fatalf("inserts[%d] = %+v, want %+v", i, fake.inserts[i], want[i])
		}
	}
}

func TestEnsureConfiguredDomainsError(t *testing.T) {
	fake := &fakeDomainExecer{err: context.DeadlineExceeded}
	err := ensureConfiguredDomains(context.Background(), fake, "fde2e.com", []string{"fde2e.com", "example.org"})
	if err == nil || !strings.Contains(err.Error(), "fde2e.com") {
		t.Fatalf("error = %v, want domain context", err)
	}
}

func TestClassifyMailDomains(t *testing.T) {
	report := classifyMailDomains("fde2e.com", []string{"fde2e.com", "example.org"}, []mailDomainRow{
		{Domain: "fde2e.com", Active: true},
		{Domain: "example.org", Active: false},
		{Domain: "legacy.example", Active: true},
		{Domain: "retired.example", Active: false},
	})
	if report.PrimaryInactive {
		t.Error("active primary reported inactive")
	}
	if len(report.ActiveAdditional) != 0 {
		t.Errorf("inactive additional domain reported active: %v", report.ActiveAdditional)
	}
	if got := strings.Join(report.UnconfiguredActive, ","); got != "legacy.example" {
		t.Errorf("unconfigured active = %q", got)
	}

	report = classifyMailDomains("fde2e.com", []string{"fde2e.com", "example.org"}, []mailDomainRow{
		{Domain: "fde2e.com", Active: false},
		{Domain: "example.org", Active: true},
	})
	if !report.PrimaryInactive {
		t.Error("inactive primary not reported")
	}
	if got := strings.Join(report.ActiveAdditional, ","); got != "example.org" {
		t.Errorf("active additional = %q", got)
	}
}

func TestNormalizeMemoryLimit(t *testing.T) {
	cases := []struct {
		name string
		in   int64
		want int64
	}{
		{"unset sentinel", math.MaxInt64, 0},
		{"zero", 0, 0},
		{"negative", -1, 0},
		{"configured", 24 << 20, 24 << 20},
	}
	for _, tc := range cases {
		if got := normalizeMemoryLimit(tc.in); got != tc.want {
			t.Errorf("%s: normalizeMemoryLimit(%d) = %d, want %d", tc.name, tc.in, got, tc.want)
		}
	}
}

func TestCalculateMemoryUsed(t *testing.T) {
	cases := []struct {
		name     string
		sys      int64
		released int64
		want     int64
	}{
		{"normal", 100, 20, 80},
		{"fully released", 100, 100, 0},
		{"over released clamps to zero", 100, 120, 0},
		{"nothing released", 100, 0, 100},
	}
	for _, tc := range cases {
		if got := calculateMemoryUsed(tc.sys, tc.released); got != tc.want {
			t.Errorf("%s: calculateMemoryUsed(%d, %d) = %d, want %d", tc.name, tc.sys, tc.released, got, tc.want)
		}
	}
}

func TestCalculateMemoryWarning(t *testing.T) {
	const mib = int64(1 << 20)
	cases := []struct {
		name  string
		used  int64
		limit int64
		want  bool
	}{
		{"well below limit", 10 * mib, 24 * mib, false},
		{"just below threshold", 20 * mib, 24 * mib, false}, // 85% of 24MiB = 20.4MiB
		{"at threshold", 85, 100, true},
		{"above threshold", 22 * mib, 24 * mib, true},
		{"unlimited", 1 << 30, 0, false},
		{"negative limit", 1 << 30, -1, false},
		{"zero used", 0, 100, false},
		{"default sentinel never warns", 1 << 30, math.MaxInt64, false},
	}
	for _, tc := range cases {
		if got := calculateMemoryWarning(tc.used, tc.limit); got != tc.want {
			t.Errorf("%s: calculateMemoryWarning(%d, %d) = %v, want %v", tc.name, tc.used, tc.limit, got, tc.want)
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
	if status.MemoryUsedBytes < 0 || status.MemoryUsedBytes > status.MemorySysBytes {
		t.Fatalf("memoryUsedBytes = %d, want 0..memorySysBytes(%d)", status.MemoryUsedBytes, status.MemorySysBytes)
	}
	rawLimit := debug.SetMemoryLimit(-1)
	if got, want := status.MemoryLimitBytes, normalizeMemoryLimit(rawLimit); got != want {
		t.Fatalf("memoryLimitBytes = %d, want normalized current soft limit %d (raw %d)", got, want, rawLimit)
	}
	if status.MemoryWarning != calculateMemoryWarning(status.MemoryUsedBytes, status.MemoryLimitBytes) {
		t.Fatalf("memoryWarning = %v, want derived value", status.MemoryWarning)
	}
	// The default process-wide limit is math.MaxInt64 ("unset"); it must be
	// reported as 0 and must not raise a warning. Skip this exact assertion if
	// the test runner configured GOMEMLIMIT explicitly.
	if rawLimit == math.MaxInt64 {
		if status.MemoryLimitBytes != 0 {
			t.Fatalf("unset limit normalized to %d, want 0", status.MemoryLimitBytes)
		}
		if status.MemoryWarning {
			t.Fatal("unset limit must not raise memoryWarning")
		}
	}
}
