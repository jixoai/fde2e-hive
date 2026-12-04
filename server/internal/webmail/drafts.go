package webmail

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jixoai/fde2e-hive/server/internal/mail"
)

// SaveDraft stores a composer snapshot in the Drafts mailbox.
//
// JMAP treats message content as immutable: bodyValues/attachments cannot be
// patched on an existing Email. Replacing a draft therefore means creating a
// new Email and retiring the previous one, which is exactly what SaveDraft
// does when req.DraftID is set. The new id is returned even when retiring the
// old copy fails, so a transient engine error can never lose the newest text.
func (s *Service) SaveDraft(ctx context.Context, mb *mail.Mailbox, req DraftRequest) (*DraftResult, error) {
	recipients, err := validateDraftRequest(req)
	if err != nil {
		return nil, err
	}
	oldID := strings.TrimSpace(req.DraftID)
	if oldID != "" {
		if err := ValidateID("draftId", oldID); err != nil {
			return nil, err
		}
	}
	account, err := s.account(ctx, mb)
	if err != nil {
		return nil, err
	}
	responses, err := s.client.Invoke(ctx, mb.Address, []Call{
		{Name: "Identity/get", Args: map[string]any{"accountId": account.AccountID}},
		{Name: "Mailbox/get", Args: map[string]any{
			"accountId":  account.AccountID,
			"properties": mailboxProperties,
		}},
	})
	if err != nil {
		return nil, err
	}
	identities, err := parseIdentityGet(responses[0])
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrDraftFailed, err)
	}
	mailboxes, _, err := parseMailboxGet(responses[1])
	if err != nil {
		return nil, err
	}
	identity := selectedIdentity(identities, req.IdentityID, mb.Address)
	if identity == nil || identity.ID == "" || identity.Email == "" {
		return nil, Invalidf("identityId", "发件身份不存在")
	}
	draftsID := mailboxRoles(mailboxes)["drafts"]
	if draftsID == "" {
		return nil, fmt.Errorf("%w: 邮箱缺少草稿箱", ErrMailboxRoleMissing)
	}

	create := buildEmailCreate(draftsID, identity, recipients, SendRequest{
		Subject:     req.Subject,
		Text:        req.Text,
		HTML:        req.HTML,
		Attachments: req.Attachments,
	})
	setResponses, err := s.client.Invoke(ctx, mb.Address, []Call{{
		Name: "Email/set",
		Args: map[string]any{
			"accountId": account.AccountID,
			"create":    map[string]any{"draft": create},
		},
	}})
	if err != nil {
		return nil, err
	}
	set, err := parseSet(setResponses[0], "Email/set")
	if err != nil {
		return nil, err
	}
	if setErr, ok := set.NotCreated["draft"]; ok {
		return nil, draftSetError(setErr)
	}
	var created struct {
		ID string `json:"id"`
	}
	if raw, ok := set.Created["draft"]; !ok || json.Unmarshal(raw, &created) != nil || created.ID == "" {
		return nil, fmt.Errorf("%w: draft creation returned no id", ErrDraftFailed)
	}

	if oldID != "" && oldID != created.ID {
		if err := s.destroyDraft(ctx, mb.Address, account.AccountID, draftsID, oldID); err != nil {
			// The new snapshot is already durable. Keeping the previous draft
			// is recoverable; failing the save here would make autosave lose
			// the user's latest text.
			if s.log != nil {
				s.log.Warn("webmail: retire replaced draft failed", "draft", oldID, "error", err)
			}
		}
	}
	return &DraftResult{ID: created.ID, SavedAt: now().UTC().Format(time.RFC3339)}, nil
}

// DeleteDraft removes a draft after verifying that the target really lives in
// the Drafts mailbox (or carries $draft). A normal received/sent email must
// never be destroyed through this endpoint.
func (s *Service) DeleteDraft(ctx context.Context, mb *mail.Mailbox, draftID string) error {
	if err := ValidateID("draftId", draftID); err != nil {
		return err
	}
	account, err := s.account(ctx, mb)
	if err != nil {
		return err
	}
	mailboxes, err := s.Mailboxes(ctx, mb)
	if err != nil {
		return err
	}
	draftsID := mailboxRoles(mailboxes.Items)["drafts"]
	if draftsID == "" {
		return fmt.Errorf("%w: 邮箱缺少草稿箱", ErrMailboxRoleMissing)
	}
	return s.destroyDraft(ctx, mb.Address, account.AccountID, draftsID, draftID)
}

func (s *Service) destroyDraft(ctx context.Context, address, accountID, draftsID, draftID string) error {
	responses, err := s.client.Invoke(ctx, address, []Call{{
		Name: "Email/get",
		Args: map[string]any{
			"accountId":  accountID,
			"ids":        []string{draftID},
			"properties": []string{"id", "mailboxIds", "keywords"},
		},
	}})
	if err != nil {
		return err
	}
	if len(responses) == 0 {
		return fmt.Errorf("%w: empty Email/get response", ErrUpstream)
	}
	resp := responses[0]
	if err := methodError(resp); err != nil {
		return mapMethodError(err)
	}
	if resp.Name != "Email/get" {
		return fmt.Errorf("%w: expected Email/get, got %s", ErrUpstream, resp.Name)
	}
	var payload struct {
		List []struct {
			ID         string          `json:"id"`
			MailboxIDs map[string]bool `json:"mailboxIds"`
			Keywords   map[string]bool `json:"keywords"`
		} `json:"list"`
	}
	if err := json.Unmarshal(resp.Args, &payload); err != nil {
		return fmt.Errorf("%w: decode Email/get: %v", ErrUpstream, err)
	}
	if len(payload.List) == 0 {
		return fmt.Errorf("%w: 草稿不存在", ErrNotFound)
	}
	item := payload.List[0]
	if !item.MailboxIDs[draftsID] && !item.Keywords["$draft"] {
		return fmt.Errorf("%w: 目标邮件不是草稿", ErrInvalid)
	}

	setResponses, err := s.client.Invoke(ctx, address, []Call{{
		Name: "Email/set",
		Args: map[string]any{
			"accountId": accountID,
			"destroy":   []string{draftID},
		},
	}})
	if err != nil {
		return err
	}
	if len(setResponses) == 0 {
		return fmt.Errorf("%w: empty Email/set response", ErrUpstream)
	}
	set, err := parseSet(setResponses[0], "Email/set")
	if err != nil {
		return err
	}
	if setErr, ok := set.NotDestroyed[draftID]; ok {
		return draftSetError(setErr)
	}
	return nil
}

func validateDraftRequest(req DraftRequest) (*parsedRecipients, error) {
	total := len(req.To) + len(req.Cc) + len(req.Bcc)
	if total > maxRecipients {
		return nil, Invalidf("to", "收件人过多")
	}
	seen := map[string]bool{}
	to, err := parseRecipients("to", req.To, seen)
	if err != nil {
		return nil, err
	}
	cc, err := parseRecipients("cc", req.Cc, seen)
	if err != nil {
		return nil, err
	}
	bcc, err := parseRecipients("bcc", req.Bcc, seen)
	if err != nil {
		return nil, err
	}
	if len(req.Attachments) > maxAttachments {
		return nil, Invalidf("attachments", "附件数量过多")
	}
	var totalSize int64
	for i, attachment := range req.Attachments {
		if err := ValidateID(fmt.Sprintf("attachments[%d].blobId", i), attachment.BlobID); err != nil {
			return nil, err
		}
		if attachment.Size < 0 {
			return nil, Invalidf(fmt.Sprintf("attachments[%d].size", i), "附件大小不能为负")
		}
		if attachment.Size > MaxAttachmentBytesPerEmail {
			return nil, fmt.Errorf("%w: 附件超过 50 MB", ErrTooLarge)
		}
		totalSize += attachment.Size
	}
	if totalSize > MaxAttachmentBytesPerEmail {
		return nil, fmt.Errorf("%w: 附件合计超过 50 MB", ErrTooLarge)
	}
	if strings.ContainsRune(req.Subject, 0) {
		return nil, Invalidf("subject", "主题含有非法字符")
	}
	if strings.ContainsRune(req.Text, 0) || strings.ContainsRune(req.HTML, 0) {
		return nil, Invalidf("body", "正文含有非法字符")
	}
	return &parsedRecipients{To: to, Cc: cc, Bcc: bcc}, nil
}

func draftSetError(setErr jmapSetError) error {
	mapped := mapSetError(setErr)
	if mapped != nil {
		switch {
		case errors.Is(mapped, ErrInvalid), errors.Is(mapped, ErrTooLarge), errors.Is(mapped, ErrNotFound), errors.Is(mapped, ErrAuth):
			return mapped
		}
	}
	return fmt.Errorf("%w: %s", ErrDraftFailed, setErr.Description)
}
