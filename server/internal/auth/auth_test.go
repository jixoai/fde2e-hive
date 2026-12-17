package auth

import (
	"errors"
	"regexp"
	"strings"
	"testing"
)

// PHC from OWASP baseline parameters: 16-byte salt -> 22 b64 chars,
// 32-byte key -> 43 b64 chars (unpadded standard base64).
var phcPattern = regexp.MustCompile(`^\$argon2id\$v=19\$m=19456,t=2,p=1\$[A-Za-z0-9+/]{22}\$[A-Za-z0-9+/]{43}$`)

func TestHashPasswordPHCAndVerify(t *testing.T) {
	const password = "correct horse battery staple"

	encoded, err := HashPassword(password)
	if err != nil {
		t.Fatalf("HashPassword() error = %v", err)
	}
	if !phcPattern.MatchString(encoded) {
		t.Fatalf("HashPassword() = %q, want OWASP argon2id PHC", encoded)
	}
	if strings.Contains(encoded, password) {
		t.Fatal("encoded hash contains the plaintext password")
	}

	ok, err := VerifyPassword(encoded, password)
	if err != nil || !ok {
		t.Fatalf("VerifyPassword(correct) = (%v, %v), want (true, nil)", ok, err)
	}

	ok, err = VerifyPassword(encoded, password+"x")
	if err != nil || ok {
		t.Fatalf("VerifyPassword(wrong) = (%v, %v), want (false, nil)", ok, err)
	}
}

func TestHashPasswordUsesRandomSalt(t *testing.T) {
	a, err := HashPassword("same-password-123")
	if err != nil {
		t.Fatal(err)
	}
	b, err := HashPassword("same-password-123")
	if err != nil {
		t.Fatal(err)
	}
	if a == b {
		t.Fatal("two hashes of the same password are identical; salt is not random")
	}
}

func TestValidatePasswordPolicy(t *testing.T) {
	tests := []struct {
		name     string
		password string
		wantErr  bool
	}{
		{"min-1", strings.Repeat("a", MinPasswordLength-1), true},
		{"min", strings.Repeat("a", MinPasswordLength), false},
		{"max", strings.Repeat("a", MaxPasswordLength), false},
		{"max+1", strings.Repeat("a", MaxPasswordLength+1), true},
		{"empty", "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidatePasswordPolicy(tt.password)
			if (err != nil) != tt.wantErr {
				t.Errorf("ValidatePasswordPolicy(len=%d) error = %v, wantErr %v", len(tt.password), err, tt.wantErr)
			}
		})
	}
}

func TestHashPasswordRejectsPolicyViolation(t *testing.T) {
	if _, err := HashPassword("short"); err == nil {
		t.Fatal("HashPassword(short) error = nil, want policy error")
	}
}

func TestVerifyPasswordMalformed(t *testing.T) {
	valid, err := HashPassword("valid-password-123")
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name    string
		encoded string
	}{
		{"empty", ""},
		{"plaintext", "valid-password-123"},
		{"truncated", strings.TrimSuffix(valid, "$"+strings.Split(valid, "$")[5])},
		{"unsupported algorithm", strings.Replace(valid, "$argon2id$", "$argon2i$", 1)},
		{"unsupported version", strings.Replace(valid, "$v=19$", "$v=16$", 1)},
		{"excessive memory", strings.Replace(valid, "m=19456", "m=999999999", 1)},
		{"bad base64", strings.Replace(valid, strings.Split(valid, "$")[4], "!!!!", 1)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ok, err := VerifyPassword(tt.encoded, "valid-password-123")
			if ok {
				t.Error("VerifyPassword() = true for malformed hash")
			}
			if !errors.Is(err, ErrInvalidHash) {
				t.Errorf("VerifyPassword() error = %v, want ErrInvalidHash", err)
			}
		})
	}
}

func TestValidateUsername(t *testing.T) {
	tests := []struct {
		name   string
		raw    string
		want   string
		reason string // non-empty => expect UsernameError with this reason
	}{
		{"normalizes case and spaces", "  Alice123 ", "alice123", ""},
		{"minimum length", "abc", "abc", ""},
		{"maximum length", strings.Repeat("a", 30), strings.Repeat("a", 30), ""},
		{"too short", "ab", "", "format"},
		{"too long", strings.Repeat("a", 31), "", "format"},
		{"symbols", "alice-01", "", "format"},
		{"unicode", "用户123", "", "format"},
		{"control chars", "ali\u0000ce", "", "format"},
		{"reserved lowercase", "admin", "", "reserved"},
		{"reserved mixed case", "AdMiN", "", "reserved"},
		{"reserved contact mailbox", "Contact", "", "reserved"},
		{"reserved infra", "webrtc", "", "reserved"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ValidateUsername(tt.raw)
			if tt.reason != "" {
				var uerr *UsernameError
				if !errors.As(err, &uerr) {
					t.Fatalf("ValidateUsername(%q) error = %v, want UsernameError", tt.raw, err)
				}
				if uerr.Reason != tt.reason {
					t.Errorf("reason = %q, want %q", uerr.Reason, tt.reason)
				}
				return
			}
			if err != nil {
				t.Fatalf("ValidateUsername(%q) error = %v", tt.raw, err)
			}
			if got != tt.want {
				t.Errorf("ValidateUsername(%q) = %q, want %q", tt.raw, got, tt.want)
			}
		})
	}
}

func TestReservedUsernamesAreCovered(t *testing.T) {
	// Spot-check that the ported reserved list is not empty and normalizes.
	for _, name := range []string{"auth", "site", "tunnel", "www", "api", "hive", "localhost"} {
		if !IsReservedUsername(name) {
			t.Errorf("IsReservedUsername(%q) = false, want true", name)
		}
	}
	if IsReservedUsername("someone") {
		t.Error(`IsReservedUsername("someone") = true, want false`)
	}
}
