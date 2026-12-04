package webmail

import (
	"context"
	"strings"

	"github.com/jixoai/fde2e-hive/server/internal/mail"
)

// RecentRecipients derives a small recipient suggestion list from the most
// recent messages in Sent. It is deliberately read-only and bounded: the
// composer only needs a handful of addresses, and scanning the whole mailbox
// would be expensive.
func (s *Service) RecentRecipients(ctx context.Context, mb *mail.Mailbox, limit int) ([]EmailAddress, error) {
	if limit <= 0 {
		limit = 20
	}
	if limit > 50 {
		limit = 50
	}
	mailboxes, err := s.Mailboxes(ctx, mb)
	if err != nil {
		return nil, err
	}
	sentID := mailboxRoles(mailboxes.Items)["sent"]
	if sentID == "" {
		return []EmailAddress{}, nil
	}
	list, err := s.Emails(ctx, mb, EmailQuery{MailboxID: sentID, Limit: 50})
	if err != nil {
		return nil, err
	}
	self := strings.ToLower(mb.Address)
	seen := make(map[string]bool, limit)
	out := make([]EmailAddress, 0, limit)
	add := func(addrs []EmailAddress) {
		for _, addr := range addrs {
			email := strings.TrimSpace(addr.Email)
			key := strings.ToLower(email)
			if email == "" || key == self || seen[key] || len(out) >= limit {
				continue
			}
			seen[key] = true
			out = append(out, EmailAddress{Name: strings.TrimSpace(addr.Name), Email: email})
		}
	}
	for _, email := range list.Items {
		add(email.To)
		add(email.Cc)
	}
	return out, nil
}
