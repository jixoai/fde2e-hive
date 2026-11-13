package site

import "testing"

func TestParseHostValid(t *testing.T) {
	got, ok := ParseHost("APP-Zhangsan.Site.FDE2E.com:443")
	if !ok {
		t.Fatalf("expected host to parse")
	}
	if got.Label != "app-zhangsan" || got.FQDN != "app-zhangsan.site.fde2e.com" {
		t.Fatalf("unexpected parts: %+v", got)
	}
	if normalized := NormalizeHost("app-zhangsan.site.fde2e.com."); normalized != "app-zhangsan.site.fde2e.com" {
		t.Fatalf("trailing dot not stripped: %q", normalized)
	}
	if normalized := NormalizeHost("[::1]:8080"); normalized != "" {
		t.Fatalf("IPv6 literal must not normalise to a site host: %q", normalized)
	}
	for _, host := range []string{
		"my-app.site.fde2e.com",
		"docs-2026.site.fde2e.com",
		"a1.site.fde2e.com",
		"unknown-zhangsan.site.fde2e.com", // arbitrary labels are the new model
		"a-b.site.fde2e.com",
		// The control plane appends the account username, so registered hosts
		// are `<label>-<username>` and may be much longer than a user label.
		"bing-hiveowner.site.fde2e.com",
		"app-" + "a2345678901234567890123456789012" + "-hiveowner.site.fde2e.com",
		// Reserved-looking combinations are legitimate tenant addresses: only
		// creation-time ValidateLabel applies the reservation set.
		"site-worker.site.fde2e.com",
	} {
		if _, ok := ParseHost(host); !ok {
			t.Errorf("expected %q to parse as an endpoint host", host)
		}
	}
}

func TestParseHostInvalid(t *testing.T) {
	for _, host := range []string{
		"",
		"example.com",
		"site.fde2e.com",
		"app-zhangsan.site.fde2e.com.evil.com",
		"a.site.fde2e.com",                    // too short (site space needs 2+)
		"ab-.site.fde2e.com",                  // trailing hyphen
		"-ab.site.fde2e.com",                  // leading hyphen
		"a-b_c.site.fde2e.com",                // illegal character
		"app-admin-extra.site.fde2e.com.evil", // wrong suffix
		"app-" + "a234567890123456789012345678901234567890123456789012345678901" + ".site.fde2e.com", // label > 63 chars
	} {
		if parts, ok := ParseHost(host); ok {
			t.Errorf("expected %q to be rejected, got %+v", host, parts)
		}
	}
}

func TestValidateHostLabelShape(t *testing.T) {
	for _, label := range []string{"ab", "app-zhangsan", "bing-hiveowner", "site-worker"} {
		if !validateHostLabel(label) {
			t.Errorf("validateHostLabel(%q) = false, want true", label)
		}
	}
	for _, label := range []string{"", "a", "ab-", "-ab", "a_b", "研究"} {
		if validateHostLabel(label) {
			t.Errorf("validateHostLabel(%q) = true, want false", label)
		}
	}
	if !validateHostLabel("  APP-Zhangsan  ") {
		t.Error("validateHostLabel should normalise before applying the shape rule")
	}
}

func TestValidateLabel(t *testing.T) {
	valid := []string{"my-app", "a1", "docs-2026", "x" + "y"}
	for _, raw := range valid {
		label, ok := ValidateLabel(raw)
		if !ok || label != raw {
			t.Errorf("ValidateLabel(%q) = %q,%v; want it valid", raw, label, ok)
		}
	}
	if label, ok := ValidateLabel("  My-App  "); !ok || label != "my-app" {
		t.Errorf("ValidateLabel normalisation = %q,%v", label, ok)
	}
	invalid := []string{"", "a", "ab-", "-ab", "ab_c", "网站", "app", "www", "api", "turn", "frps", "dataplane"}
	for _, raw := range invalid {
		if _, ok := ValidateLabel(raw); ok {
			t.Errorf("ValidateLabel(%q) accepted an invalid/reserved label", raw)
		}
	}
}

func TestReservedLabelsExposeInfrastructureNames(t *testing.T) {
	reserved := map[string]bool{}
	for _, label := range ReservedLabels() {
		reserved[label] = true
	}
	for _, want := range []string{"www", "api", "admin", "mail", "ftp", "ns", "root", "system", "hive", "status", "support", "turn", "stun", "frps", "dataplane"} {
		if !reserved[want] {
			t.Errorf("reserved labels missing %q", want)
		}
	}
}
