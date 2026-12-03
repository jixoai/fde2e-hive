package webmail

import "testing"

func TestSanitizeFilenameStripsBidiAndControls(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"invoice\u202Efdp.exe", "invoicefdp.exe"},
		{"a\u202Ab\u202Bc\u202Cd\u202De", "abcde"},
		{"a\u2066b\u2067c\u2068d\u2069e", "abcde"},
		{"a\u200Eb\u200Fc", "abc"},
		{"a\x00b\r\nc", "abc"},
		{"a\u007fb\u0080c", "abc"},
		{"..", "attachment"},
		{"  report.pdf  ", "report.pdf"},
	}
	for _, tc := range cases {
		if got := sanitizeFilename(tc.in); got != tc.want {
			t.Errorf("sanitizeFilename(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
