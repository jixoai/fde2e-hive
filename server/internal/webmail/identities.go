package webmail

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/jixoai/fde2e-hive/server/internal/mail"
)

// MaxSignatureRunes bounds an identity signature. Stalwart stores it as a
// plain string; the limit keeps a malicious client from writing megabyte
// values into the mail engine.
const MaxSignatureRunes = 2000

// UpdateIdentitySignature updates the text signature of one engine identity.
// An empty signature clears it.
func (s *Service) UpdateIdentitySignature(ctx context.Context, mb *mail.Mailbox, identityID, signature string) error {
	if err := ValidateID("identityId", identityID); err != nil {
		return err
	}
	signature = strings.TrimSpace(strings.ReplaceAll(signature, "\r\n", "\n"))
	if utf8.RuneCountInString(signature) > MaxSignatureRunes {
		return Invalidf("textSignature", "签名不能超过 %d 个字符", MaxSignatureRunes)
	}
	account, err := s.account(ctx, mb)
	if err != nil {
		return err
	}
	responses, err := s.client.Invoke(ctx, mb.Address, []Call{{
		Name: "Identity/set",
		Args: map[string]any{
			"accountId": account.AccountID,
			"update": map[string]any{
				identityID: map[string]any{"textSignature": signature},
			},
		},
	}})
	if err != nil {
		return err
	}
	if len(responses) == 0 {
		return fmt.Errorf("%w: empty Identity/set response", ErrUpstream)
	}
	resp := responses[0]
	if err := methodError(resp); err != nil {
		return mapMethodError(err)
	}
	if resp.Name != "Identity/set" {
		return fmt.Errorf("%w: expected Identity/set, got %s", ErrUpstream, resp.Name)
	}
	var payload struct {
		NotUpdated map[string]json.RawMessage `json:"notUpdated"`
	}
	if err := json.Unmarshal(resp.Args, &payload); err != nil {
		return fmt.Errorf("%w: decode Identity/set: %v", ErrUpstream, err)
	}
	if len(payload.NotUpdated) > 0 {
		return fmt.Errorf("%w: identity was not updated", ErrUpstream)
	}
	return nil
}
