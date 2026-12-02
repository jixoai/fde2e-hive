package webmail

import (
	"errors"
	"testing"
)

func TestValidateMailboxAddressRejectsMasterInjection(t *testing.T) {
	cases := []string{
		"user@fde2e.com%admin@fde2e.com",
		"user%admin@fde2e.com",
		"user:pass@fde2e.com",
		" user@fde2e.com",
		"user@fde2e.com ",
		"user@fde2e.com\n",
		"user@fde2e.com\r\nBcc: evil@example.com",
		"not-an-address",
		"user@localhost",
		"admin@fde2e.com",
	}
	for _, address := range cases {
		if err := ValidateMailboxAddress(address, "admin@fde2e.com"); err == nil {
			t.Errorf("ValidateMailboxAddress(%q) = nil, want error", address)
		} else if !errors.Is(err, ErrAccountInvalid) {
			t.Errorf("ValidateMailboxAddress(%q) error = %v, want ErrAccountInvalid", address, err)
		}
	}
	if err := ValidateMailboxAddress("hiveowner@fde2e.com", "admin@fde2e.com"); err != nil {
		t.Fatalf("valid address rejected: %v", err)
	}
}

func TestValidateIDIsOpaqueButPathSafe(t *testing.T) {
	for _, id := range []string{"a", "maaaaad", "e-draft_1.2", "abc%2Fd"} {
		if err := ValidateID("id", id); err != nil {
			t.Errorf("ValidateID(%q) = %v, want nil", id, err)
		}
	}
	for _, id := range []string{"", "a/b", `a\b`, "a b", "a\nb", "\x00"} {
		if err := ValidateID("id", id); err == nil {
			t.Errorf("ValidateID(%q) = nil, want error", id)
		}
	}
}

func TestValidateSendRequestGrouping(t *testing.T) {
	s := &Service{}
	req := SendRequest{
		To:  []AddressInput{{Name: "A", Email: "a@example.com"}, {Email: "a@example.com"}},
		Cc:  []AddressInput{{Email: "c@example.com"}},
		Bcc: []AddressInput{{Email: "b@example.com"}},
	}
	parsed, err := s.validateSendRequest(nil, req)
	if err != nil {
		t.Fatalf("validateSendRequest: %v", err)
	}
	if len(parsed.To) != 1 || len(parsed.Cc) != 1 || len(parsed.Bcc) != 1 {
		t.Errorf("grouping = %d/%d/%d, want 1/1/1", len(parsed.To), len(parsed.Cc), len(parsed.Bcc))
	}
	if len(parsed.Envelope) != 3 {
		t.Errorf("envelope = %v, want 3 unique recipients", parsed.Envelope)
	}
}

func TestValidateSendRequestRejectsClientAccount(t *testing.T) {
	s := &Service{}
	req := SendRequest{
		To:        []AddressInput{{Email: "a@example.com"}},
		AccountID: "someone-else",
	}
	if _, err := s.validateSendRequest(nil, req); !errors.Is(err, ErrInvalid) {
		t.Fatalf("client accountId error = %v, want ErrInvalid", err)
	}
	req.AccountID = ""
	req.Address = "other@fde2e.com"
	if _, err := s.validateSendRequest(nil, req); !errors.Is(err, ErrInvalid) {
		t.Fatalf("client address error = %v, want ErrInvalid", err)
	}
}

func TestValidateSendRequestAttachmentLimits(t *testing.T) {
	s := &Service{}
	req := SendRequest{
		To: []AddressInput{{Email: "a@example.com"}},
		Attachments: []AttachmentInput{
			{BlobID: "b1", Size: MaxAttachmentBytesPerEmail},
			{BlobID: "b2", Size: 2},
		},
	}
	if _, err := s.validateSendRequest(nil, req); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("oversize attachment total error = %v, want ErrTooLarge", err)
	}
}

func TestValidateIdempotencyKey(t *testing.T) {
	for _, key := range []string{"req-12345678", "abc", "A.B:C_D-1"} {
		if err := validateIdempotencyKey(key); err != nil {
			t.Errorf("validateIdempotencyKey(%q) = %v", key, err)
		}
	}
	for _, key := range []string{"", "has space", "中文", "a\tb"} {
		if err := validateIdempotencyKey(key); err == nil {
			t.Errorf("validateIdempotencyKey(%q) = nil, want error", key)
		}
	}
}

func TestFlattenStateChangeUsesTargetAccountOnly(t *testing.T) {
	raw := []byte(`{"@type":"StateChange","changed":{"target":{"Mailbox":"m2","Email":"e2"},"other":{"Email":"secret"}}}`)
	changed, err := flattenStateChange(raw, "target")
	if err != nil {
		t.Fatalf("flattenStateChange: %v", err)
	}
	if changed["Mailbox"] != "m2" || changed["Email"] != "e2" {
		t.Errorf("changed = %v", changed)
	}
	if len(changed) != 2 {
		t.Errorf("cross-account state leaked: %v", changed)
	}
}
