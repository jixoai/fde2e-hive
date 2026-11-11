package site

import "testing"

func TestParseHostValid(t *testing.T) {
	got, ok := ParseHost("APP-Zhangsan.Site.FDE2E.com:443")
	if !ok {
		t.Fatalf("expected host to parse")
	}
	if got.ServiceSlug != "app" || got.Username != "zhangsan" || got.FQDN != "app-zhangsan.site.fde2e.com" {
		t.Fatalf("unexpected parts: %+v", got)
	}
	if normalized := NormalizeHost("app-zhangsan.site.fde2e.com."); normalized != "app-zhangsan.site.fde2e.com" {
		t.Fatalf("trailing dot not stripped: %q", normalized)
	}
	if normalized := NormalizeHost("[::1]:8080"); normalized != "" {
		t.Fatalf("IPv6 literal must not normalise to a site host: %q", normalized)
	}
}

func TestParseHostInvalid(t *testing.T) {
	for _, host := range []string{
		"",
		"example.com",
		"unknown-zhangsan.site.fde2e.com",
		"app-admin.site.fde2e.com", // reserved username
		"app-zhang_san.site.fde2e.com",
		"site.fde2e.com",
		"app.site.fde2e.com",
		"app-zhangsan.site.fde2e.com.evil.com",
		"gateway.site.fde2e.com",
		"a-b.site.fde2e.com", // username too short
		"app-" + "a2345678901234567890123456789012" + ".site.fde2e.com", // 31-char username
	} {
		if parts, ok := ParseHost(host); ok {
			t.Errorf("expected %q to be rejected, got %+v", host, parts)
		}
	}
}

func TestParseHostRoundTrip(t *testing.T) {
	for _, service := range ServiceSlugs {
		fqdn := BuildFQDN(service, "Alice01")
		parts, ok := ParseHost(fqdn)
		if !ok {
			t.Fatalf("%s: built fqdn %q does not parse", service, fqdn)
		}
		if parts.ServiceSlug != service || parts.Username != "alice01" {
			t.Fatalf("%s: round trip mismatch: %+v", service, parts)
		}
	}
}

func TestParseHostRejectsReservedLabel(t *testing.T) {
	for _, host := range []string{
		"site-worker.site.fde2e.com",
		"sitegateway.site.fde2e.com",
		"registry-ui.site.fde2e.com",
	} {
		if _, ok := ParseHost(host); ok {
			t.Errorf("reserved host label accepted: %q", host)
		}
	}
}
