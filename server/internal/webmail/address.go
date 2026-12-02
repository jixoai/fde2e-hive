package webmail

import (
	"fmt"
	netmail "net/mail"
	"strings"
	"unicode"
)

// ValidateMailboxAddress is the master-user injection guard. The address is
// used as the left side of Stalwart's `target%admin` Basic username, so it must
// be a plain single address and must never contain the '%' separator, CR/LF or
// a colon. The address always comes from the Hive control plane; this function
// exists to fail closed if bad data ever reaches the row.
func ValidateMailboxAddress(address, adminUser string) error {
	if address == "" {
		return fmt.Errorf("%w: empty address", ErrAccountInvalid)
	}
	if address != strings.TrimSpace(address) {
		return fmt.Errorf("%w: address has surrounding whitespace", ErrAccountInvalid)
	}
	if strings.ContainsAny(address, "%\r\n\x00:") {
		return fmt.Errorf("%w: address contains a forbidden separator", ErrAccountInvalid)
	}
	if strings.Count(address, "@") != 1 {
		return fmt.Errorf("%w: address must be local@domain", ErrAccountInvalid)
	}
	local, domain, _ := strings.Cut(address, "@")
	if local == "" || domain == "" || !strings.Contains(domain, ".") {
		return fmt.Errorf("%w: address must be local@domain", ErrAccountInvalid)
	}
	for _, r := range address {
		if r <= ' ' || r == unicode.ReplacementChar || r == 0x7f {
			return fmt.Errorf("%w: address contains control characters", ErrAccountInvalid)
		}
	}
	parsed, err := netmail.ParseAddress(address)
	if err != nil || parsed.Name != "" || !strings.EqualFold(parsed.Address, address) {
		return fmt.Errorf("%w: address is not a plain mailbox address", ErrAccountInvalid)
	}
	if adminUser != "" && strings.EqualFold(address, adminUser) {
		// The administrator account is the auth principal; never let a
		// control-plane row turn the BFF into an admin-token proxy.
		return fmt.Errorf("%w: target address equals the mail administrator", ErrAccountInvalid)
	}
	return nil
}

// ValidateID accepts JMAP opaque ids. JMAP ids are short strings (not UUIDs),
// so they are never parsed, only bounded and stripped of path/control hazards.
func ValidateID(field, id string) error {
	if id == "" {
		return Invalidf(field, "不能为空")
	}
	if len(id) > 256 {
		return Invalidf(field, "过长")
	}
	for _, r := range id {
		if r < 0x21 || r == 0x7f || r == '/' || r == '\\' || unicode.IsSpace(r) {
			return Invalidf(field, "含有非法字符")
		}
	}
	return nil
}
