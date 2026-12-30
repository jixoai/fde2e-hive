package domainscope

import (
	"errors"
	"strings"
	"testing"
)

func TestNormalizeScope(t *testing.T) {
	cases := []struct {
		name    string
		raw     string
		want    string
		wantErr error
	}{
		{name: "plain", raw: "example.com", want: "example.com"},
		{name: "uppercase lowered", raw: "EXAMPLE.COM", want: "example.com"},
		{name: "mixed case", raw: "QaQ.Example.Com", want: "qaq.example.com"},
		{name: "whitespace trimmed", raw: "  example.com  ", want: "example.com"},
		{name: "trailing dot stripped", raw: "example.com.", want: "example.com"},
		{name: "punycode ascii labels", raw: "xn--bcher-kva.example.com", want: "xn--bcher-kva.example.com"},
		{name: "leading hyphen label rejected", raw: "-example.com", wantErr: ErrInvalid},
		{name: "trailing hyphen label rejected", raw: "example-.com", wantErr: ErrInvalid},
		{name: "single label rejected", raw: "localhost", wantErr: ErrInvalid},
		{name: "empty", raw: "", wantErr: ErrEmpty},
		{name: "dot only", raw: ".", wantErr: ErrInvalid},
		{name: "wildcard star rejected", raw: "*.example.com", wantErr: ErrWildcard},
		{name: "wildcard double star rejected", raw: "**.example.com", wantErr: ErrWildcard},
		{name: "internal star rejected", raw: "exa*mple.com", wantErr: ErrWildcard},
		{name: "double dot rejected", raw: "bad_label..com", wantErr: ErrInvalid},
		{name: "underscore rejected", raw: "bad_label.com", wantErr: ErrInvalid},
		{name: "space inside rejected", raw: "exa mple.com", wantErr: ErrInvalid},
		{name: "path rejected", raw: "example.com/a", wantErr: ErrInvalid},
		{name: "label too long", raw: strings.Repeat("a", 64) + ".com", wantErr: ErrInvalid},
		{name: "total too long", raw: strings.Repeat("a.", 128) + "com", wantErr: ErrTooLong},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := NormalizeScope(tc.raw)
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("NormalizeScope(%q) error = %v, want %v", tc.raw, err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("NormalizeScope(%q) unexpected error: %v", tc.raw, err)
			}
			if got != tc.want {
				t.Errorf("NormalizeScope(%q) = %q, want %q", tc.raw, got, tc.want)
			}
		})
	}
}

func TestScopeCovers(t *testing.T) {
	cases := []struct {
		scope, fqdn string
		want        bool
	}{
		{"example.com", "example.com", true},
		{"example.com", "alpha.example.com", true},
		{"example.com", "x.y.example.com", true},
		{"qaq.example.com", "x.qaq.example.com", true},
		{"qaq.example.com", "a.b.qaq.example.com", true},
		{"qaq.example.com", "qaq.example.com", true},
		{"qaq.example.com", "example.com", false},
		{"example.com", "notexample.com", false},
		{"example.com", "evil-example.com", false},
		{"example.com", "example.com.evil.net", false},
		{"EXAMPLE.COM", "Alpha.Example.Com.", true},
		{"example.com.", "alpha.example.com", true},
		{"**.example.com", "alpha.example.com", true},
		{"example.com", "", false},
		{"", "example.com", false},
		{"xn--bcher-kva.example.com", "a.xn--bcher-kva.example.com", true},
		// Hardened shapes: single-label scopes/fqdns, leading dots, repeated dots,
		// whitespace labels and raw Unicode (non-punycode) never match.
		{"com", "example.com", false},
		{"example.com", "com", false},
		{"localhost", "localhost", false},
		{"example.com", ".example.com", false},
		{"example.com", "alpha..example.com", false},
		{"example.com", "alpha.example.com..", false},
		{"example.com", "alpha example.com", false},
		{"example.com", "alpha.example .com", false},
		{"example.com", "bücher.example.com", false},
		{"exa mple.com", "exa mple.com", false},
	}
	for _, tc := range cases {
		if got := ScopeCovers(tc.scope, tc.fqdn); got != tc.want {
			t.Errorf("ScopeCovers(%q, %q) = %v, want %v", tc.scope, tc.fqdn, got, tc.want)
		}
	}
}

func TestScopeContains(t *testing.T) {
	cases := []struct {
		parent, child string
		want          bool
	}{
		{"example.com", "example.com", true},
		{"example.com", "qaq.example.com", true},
		{"example.com", "a.b.qaq.example.com", true},
		{"qaq.example.com", "example.com", false},
		{"example.com", "notexample.com", false},
		{"example.com", "evil-example.com", false},
		{"EXAMPLE.COM", "QaQ.Example.Com", true},
		{"", "example.com", false},
		// Hardened shapes reject single-label and malformed dotted inputs.
		{"com", "example.com", false},
		{"example.com", "com", false},
		{"example.com", ".example.com", false},
		{"example.com", "a..example.com", false},
	}
	for _, tc := range cases {
		if got := ScopeContains(tc.parent, tc.child); got != tc.want {
			t.Errorf("ScopeContains(%q, %q) = %v, want %v", tc.parent, tc.child, got, tc.want)
		}
	}
}

func TestMatchAny(t *testing.T) {
	scopes := []string{"example.com", "qaq.example.com"}
	for _, fqdn := range []string{"example.com", "a.example.com", "x.qaq.example.com", "qaq.example.com"} {
		if !MatchAny(scopes, fqdn) {
			t.Errorf("MatchAny(%v, %q) = false, want true", scopes, fqdn)
		}
	}
	for _, fqdn := range []string{"evil-example.com", "notexample.com", "other.com"} {
		if MatchAny(scopes, fqdn) {
			t.Errorf("MatchAny(%v, %q) = true, want false", scopes, fqdn)
		}
	}
	if MatchAny(nil, "example.com") {
		t.Error("MatchAny(nil, ...) = true, want false")
	}
}
