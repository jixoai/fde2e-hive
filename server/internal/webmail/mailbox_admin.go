package webmail

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/jixoai/fde2e-hive/server/internal/mail"
)

const (
	maxMailboxNameRunes = 100
	maxLabelChanges     = 20
)

// CreateMailbox creates a custom label/folder. System roles are never
// accepted; the engine assigns the id and the UI picks it up via SSE/refetch.
func (s *Service) CreateMailbox(ctx context.Context, mb *mail.Mailbox, input MailboxInput) (*MailboxResult, error) {
	name, err := validateMailboxName(input.Name)
	if err != nil {
		return nil, err
	}
	parentID := strings.TrimSpace(input.ParentID)
	if parentID != "" {
		if err := ValidateID("parentId", parentID); err != nil {
			return nil, err
		}
		list, err := s.Mailboxes(ctx, mb)
		if err != nil {
			return nil, err
		}
		found := false
		for _, mailbox := range list.Items {
			if mailbox.ID == parentID {
				found = true
				break
			}
		}
		if !found {
			return nil, Invalidf("parentId", "父文件夹不存在")
		}
	}
	account, err := s.account(ctx, mb)
	if err != nil {
		return nil, err
	}
	create := map[string]any{"name": name, "isSubscribed": true}
	if parentID != "" {
		create["parentId"] = parentID
	}
	responses, err := s.client.Invoke(ctx, mb.Address, []Call{{
		Name: "Mailbox/set",
		Args: map[string]any{
			"accountId": account.AccountID,
			"create":    map[string]any{"mb": create},
		},
	}})
	if err != nil {
		return nil, err
	}
	set, err := parseSet(responses[0], "Mailbox/set")
	if err != nil {
		return nil, err
	}
	if setErr, ok := set.NotCreated["mb"]; ok {
		return nil, mailboxSetError(setErr)
	}
	var created struct {
		ID string `json:"id"`
	}
	if raw, ok := set.Created["mb"]; !ok || json.Unmarshal(raw, &created) != nil || created.ID == "" {
		return nil, fmt.Errorf("%w: mailbox creation returned no id", ErrUpstream)
	}
	return &MailboxResult{ID: created.ID, Name: name, ParentID: parentID}, nil
}

// RenameMailbox renames only custom mailboxes. Role folders stay under the
// engine's control and are rejected with a readable error.
func (s *Service) RenameMailbox(ctx context.Context, mb *mail.Mailbox, mailboxID, name string) (*MailboxResult, error) {
	if err := ValidateID("id", mailboxID); err != nil {
		return nil, err
	}
	name, err := validateMailboxName(name)
	if err != nil {
		return nil, err
	}
	target, err := s.customMailbox(ctx, mb, mailboxID)
	if err != nil {
		return nil, err
	}
	account, err := s.account(ctx, mb)
	if err != nil {
		return nil, err
	}
	responses, err := s.client.Invoke(ctx, mb.Address, []Call{{
		Name: "Mailbox/set",
		Args: map[string]any{
			"accountId": account.AccountID,
			"update":    map[string]any{mailboxID: map[string]any{"name": name}},
		},
	}})
	if err != nil {
		return nil, err
	}
	set, err := parseSet(responses[0], "Mailbox/set")
	if err != nil {
		return nil, err
	}
	if setErr, ok := set.NotUpdated[mailboxID]; ok {
		return nil, mailboxSetError(setErr)
	}
	return &MailboxResult{ID: target.ID, Name: name, Role: target.Role, ParentID: target.ParentID}, nil
}

// DeleteMailbox destroys a custom label. Emails in it keep their other
// mailboxes (JMAP removes the destroyed membership); a role folder is refused.
func (s *Service) DeleteMailbox(ctx context.Context, mb *mail.Mailbox, mailboxID string) error {
	if err := ValidateID("id", mailboxID); err != nil {
		return err
	}
	if _, err := s.customMailbox(ctx, mb, mailboxID); err != nil {
		return err
	}
	account, err := s.account(ctx, mb)
	if err != nil {
		return err
	}
	// Stalwart refuses to destroy a non-empty mailbox. Labels are normally a
	// second membership, so detach the label from its emails first; emails
	// that live only in this label must be moved by the user (never deleted
	// implicitly).
	if err := s.detachMailbox(ctx, mb, account.AccountID, mailboxID); err != nil {
		return err
	}
	responses, err := s.client.Invoke(ctx, mb.Address, []Call{{
		Name: "Mailbox/set",
		Args: map[string]any{
			"accountId": account.AccountID,
			"destroy":   []string{mailboxID},
		},
	}})
	if err != nil {
		return err
	}
	set, err := parseSet(responses[0], "Mailbox/set")
	if err != nil {
		return err
	}
	if setErr, ok := set.NotDestroyed[mailboxID]; ok {
		return mailboxSetError(setErr)
	}
	return nil
}

// detachMailbox removes one custom mailbox membership from every email that
// still has other mailboxes. Emails that exist only in this label are left in
// place and reported, because destroying them would lose mail.
func (s *Service) detachMailbox(ctx context.Context, mb *mail.Mailbox, accountID, mailboxID string) error {
	responses, err := s.client.Invoke(ctx, mb.Address, []Call{
		{Name: "Email/query", Args: map[string]any{
			"accountId":      accountID,
			"filter":         map[string]any{"inMailbox": mailboxID},
			"limit":          500,
			"calculateTotal": true,
		}, ID: "q"},
		{Name: "Email/get", Args: map[string]any{
			"accountId":  accountID,
			"#ids":       map[string]any{"resultOf": "q", "name": "Email/query", "path": "/ids"},
			"properties": []string{"id", "mailboxIds"},
		}, ID: "g"},
	})
	if err != nil {
		return err
	}
	for _, resp := range responses {
		if err := methodError(resp); err != nil {
			return mapMethodError(err)
		}
	}
	var query struct {
		IDs   []string `json:"ids"`
		Total int      `json:"total"`
	}
	if err := json.Unmarshal(responses[0].Args, &query); err != nil {
		return fmt.Errorf("%w: decode Email/query: %v", ErrUpstream, err)
	}
	if query.Total > len(query.IDs) {
		return Invalidf("id", "标签里的邮件超过 500 封，请先分批移除标签")
	}
	var payload struct {
		List []struct {
			ID         string          `json:"id"`
			MailboxIDs map[string]bool `json:"mailboxIds"`
		} `json:"list"`
	}
	if err := json.Unmarshal(responses[1].Args, &payload); err != nil {
		return fmt.Errorf("%w: decode Email/get: %v", ErrUpstream, err)
	}
	patches := make(map[string]any, len(payload.List))
	onlyHere := 0
	for _, email := range payload.List {
		count := 0
		for _, on := range email.MailboxIDs {
			if on {
				count++
			}
		}
		if count <= 1 {
			onlyHere++
			continue
		}
		patches[email.ID] = map[string]any{"mailboxIds/" + mailboxID: false}
	}
	if onlyHere > 0 {
		return Invalidf("id", "标签里还有 %d 封仅属于该标签的邮件，请先移动到其它文件夹", onlyHere)
	}
	ids := make([]string, 0, len(patches))
	for id := range patches {
		ids = append(ids, id)
	}
	for start := 0; start < len(ids); start += 100 {
		end := start + 100
		if end > len(ids) {
			end = len(ids)
		}
		chunk := make(map[string]any, end-start)
		for _, id := range ids[start:end] {
			chunk[id] = patches[id]
		}
		updateResponses, err := s.client.Invoke(ctx, mb.Address, []Call{{
			Name: "Email/set",
			Args: map[string]any{"accountId": accountID, "update": chunk},
		}})
		if err != nil {
			return err
		}
		set, err := parseSet(updateResponses[0], "Email/set")
		if err != nil {
			return err
		}
		if len(set.NotUpdated) > 0 {
			for id, setErr := range set.NotUpdated {
				return fmt.Errorf("%w: 移除标签失败 %s: %s", ErrUpstream, id, setErr.Description)
			}
		}
	}
	return nil
}

// UpdateEmailLabels adds/removes custom mailbox memberships without moving the
// message out of its current folders. This is the label semantic: a message
// can stay in Inbox while also belonging to "客户" and "待办".
func (s *Service) UpdateEmailLabels(ctx context.Context, mb *mail.Mailbox, emailID string, input EmailMailboxInput) error {
	if err := ValidateID("id", emailID); err != nil {
		return err
	}
	add, err := normalizeLabelIDs("add", input.Add)
	if err != nil {
		return err
	}
	remove, err := normalizeLabelIDs("remove", input.Remove)
	if err != nil {
		return err
	}
	if len(add)+len(remove) == 0 {
		return Invalidf("add", "至少提供一个标签变更")
	}
	list, err := s.Mailboxes(ctx, mb)
	if err != nil {
		return err
	}
	custom := map[string]bool{}
	for _, mailbox := range list.Items {
		if mailbox.Role == "" {
			custom[mailbox.ID] = true
		}
	}
	for _, id := range add {
		if !custom[id] {
			return Invalidf("add", "只能添加自定义标签")
		}
	}
	for _, id := range remove {
		if !custom[id] {
			return Invalidf("remove", "只能移除自定义标签")
		}
	}

	account, err := s.account(ctx, mb)
	if err != nil {
		return err
	}
	current, err := s.emailMailboxIDs(ctx, mb, account.AccountID, emailID)
	if err != nil {
		return err
	}
	remaining := map[string]bool{}
	for id, on := range current {
		if on {
			remaining[id] = true
		}
	}
	for _, id := range remove {
		delete(remaining, id)
	}
	for _, id := range add {
		remaining[id] = true
	}
	if len(remaining) == 0 {
		return Invalidf("remove", "邮件至少保留一个文件夹")
	}

	patch := map[string]any{}
	for _, id := range add {
		patch["mailboxIds/"+id] = true
	}
	for _, id := range remove {
		patch["mailboxIds/"+id] = false
	}
	responses, err := s.client.Invoke(ctx, mb.Address, []Call{{
		Name: "Email/set",
		Args: map[string]any{
			"accountId": account.AccountID,
			"update":    map[string]any{emailID: patch},
		},
	}})
	if err != nil {
		return err
	}
	set, err := parseSet(responses[0], "Email/set")
	if err != nil {
		return err
	}
	if setErr, ok := set.NotUpdated[emailID]; ok {
		return mapSetError(setErr)
	}
	return nil
}

func (s *Service) customMailbox(ctx context.Context, mb *mail.Mailbox, mailboxID string) (*MailboxInfo, error) {
	list, err := s.Mailboxes(ctx, mb)
	if err != nil {
		return nil, err
	}
	for index := range list.Items {
		mailbox := &list.Items[index]
		if mailbox.ID != mailboxID {
			continue
		}
		if mailbox.Role != "" {
			return nil, Invalidf("id", "系统文件夹不能重命名或删除")
		}
		return mailbox, nil
	}
	return nil, fmt.Errorf("%w: 文件夹不存在", ErrNotFound)
}

func (s *Service) emailMailboxIDs(ctx context.Context, mb *mail.Mailbox, accountID, emailID string) (map[string]bool, error) {
	responses, err := s.client.Invoke(ctx, mb.Address, []Call{{
		Name: "Email/get",
		Args: map[string]any{
			"accountId":  accountID,
			"ids":        []string{emailID},
			"properties": []string{"id", "mailboxIds"},
		},
	}})
	if err != nil {
		return nil, err
	}
	if err := methodError(responses[0]); err != nil {
		return nil, mapMethodError(err)
	}
	var payload struct {
		List []struct {
			MailboxIDs map[string]bool `json:"mailboxIds"`
		} `json:"list"`
	}
	if err := json.Unmarshal(responses[0].Args, &payload); err != nil {
		return nil, fmt.Errorf("%w: decode Email/get: %v", ErrUpstream, err)
	}
	if len(payload.List) == 0 {
		return nil, fmt.Errorf("%w: 邮件不存在", ErrNotFound)
	}
	return payload.List[0].MailboxIDs, nil
}

func normalizeLabelIDs(field string, ids []string) ([]string, error) {
	if len(ids) > maxLabelChanges {
		return nil, Invalidf(field, "标签变更数量过多")
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(ids))
	for index, raw := range ids {
		id := strings.TrimSpace(raw)
		if id == "" || seen[id] {
			continue
		}
		if err := ValidateID(fmt.Sprintf("%s[%d]", field, index), id); err != nil {
			return nil, err
		}
		seen[id] = true
		out = append(out, id)
	}
	return out, nil
}

func validateMailboxName(raw string) (string, error) {
	name := strings.TrimSpace(strings.ReplaceAll(raw, "\x00", ""))
	name = strings.ReplaceAll(name, "\r", " ")
	name = strings.ReplaceAll(name, "\n", " ")
	name = strings.TrimSpace(name)
	if name == "" {
		return "", Invalidf("name", "名称不能为空")
	}
	if utf8.RuneCountInString(name) > maxMailboxNameRunes {
		return "", Invalidf("name", "名称不能超过 %d 个字符", maxMailboxNameRunes)
	}
	return name, nil
}

func mailboxSetError(setErr jmapSetError) error {
	switch setErr.Type {
	case "notFound":
		return fmt.Errorf("%w: %s", ErrNotFound, setErr.Description)
	case "invalidProperties", "invalidArguments":
		return fmt.Errorf("%w: %s", ErrInvalid, setErr.Description)
	case "forbidden", "accountNotFound", "accountReadOnly":
		return fmt.Errorf("%w: %s", ErrAuth, setErr.Description)
	default:
		return fmt.Errorf("%w: %s", ErrUpstream, setErr.Description)
	}
}
