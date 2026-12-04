package webmail

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/jixoai/fde2e-hive/server/internal/mail"
)

const (
	maxContacts       = 200
	maxContactEmails  = 5
	maxContactNameLen = 200
)

// Contacts returns the account's address-book cards flattened for the
// composer. It is read-only and bounded; management (create/delete) uses the
// same JMAP Contacts capability.
func (s *Service) Contacts(ctx context.Context, mb *mail.Mailbox) (*ContactList, error) {
	account, err := s.account(ctx, mb)
	if err != nil {
		return nil, err
	}
	responses, err := s.client.InvokeContacts(ctx, mb.Address, []Call{
		{Name: "ContactCard/query", Args: map[string]any{
			"accountId": account.AccountID,
			"limit":     maxContacts,
		}, ID: "q"},
		{Name: "ContactCard/get", Args: map[string]any{
			"accountId":  account.AccountID,
			"#ids":       map[string]any{"resultOf": "q", "name": "ContactCard/query", "path": "/ids"},
			"properties": []string{"id", "name", "emails"},
		}, ID: "g"},
	})
	if err != nil {
		return nil, err
	}
	for _, resp := range responses {
		if err := methodError(resp); err != nil {
			return nil, mapMethodError(err)
		}
	}
	if len(responses) < 2 || responses[0].Name != "ContactCard/query" || responses[1].Name != "ContactCard/get" {
		return nil, fmt.Errorf("%w: unexpected contacts response", ErrUpstream)
	}
	var query struct {
		QueryState string `json:"queryState"`
	}
	_ = json.Unmarshal(responses[0].Args, &query)
	var payload struct {
		State string        `json:"state"`
		List  []contactCard `json:"list"`
	}
	if err := json.Unmarshal(responses[1].Args, &payload); err != nil {
		return nil, fmt.Errorf("%w: decode ContactCard/get: %v", ErrUpstream, err)
	}
	items := make([]Contact, 0, len(payload.List))
	for _, card := range payload.List {
		emails := card.emailAddresses()
		if len(emails) == 0 {
			continue
		}
		items = append(items, Contact{ID: card.ID, Name: card.displayName(), Emails: emails})
	}
	sort.SliceStable(items, func(i, j int) bool {
		left, right := strings.ToLower(items[i].Name), strings.ToLower(items[j].Name)
		if left == right {
			return items[i].Emails[0] < items[j].Emails[0]
		}
		if left == "" {
			return false
		}
		if right == "" {
			return true
		}
		return left < right
	})
	state := payload.State
	if state == "" {
		state = query.QueryState
	}
	return &ContactList{Items: items, State: state}, nil
}

// CreateContact stores one individual card in the default address book.
func (s *Service) CreateContact(ctx context.Context, mb *mail.Mailbox, input ContactInput) (*Contact, error) {
	email := strings.TrimSpace(input.Email)
	if err := validateEmailAddress(email); err != nil {
		return nil, Invalidf("email", "邮箱地址不合法")
	}
	name := clip(strings.TrimSpace(strings.ReplaceAll(input.Name, "\x00", "")), maxContactNameLen)
	if name == "" {
		local, _, _ := strings.Cut(email, "@")
		name = local
	}
	account, err := s.account(ctx, mb)
	if err != nil {
		return nil, err
	}
	responses, err := s.client.InvokeContacts(ctx, mb.Address, []Call{{
		Name: "AddressBook/get",
		Args: map[string]any{"accountId": account.AccountID},
	}})
	if err != nil {
		return nil, err
	}
	if err := methodError(responses[0]); err != nil {
		return nil, mapMethodError(err)
	}
	var books struct {
		List []struct {
			ID        string `json:"id"`
			IsDefault bool   `json:"isDefault"`
		} `json:"list"`
	}
	if err := json.Unmarshal(responses[0].Args, &books); err != nil {
		return nil, fmt.Errorf("%w: decode AddressBook/get: %v", ErrUpstream, err)
	}
	bookID := ""
	for _, book := range books.List {
		if book.IsDefault && book.ID != "" {
			bookID = book.ID
			break
		}
	}
	if bookID == "" && len(books.List) > 0 {
		bookID = books.List[0].ID
	}
	if bookID == "" {
		return nil, fmt.Errorf("%w: 账号没有可用的通讯录", ErrNotFound)
	}

	setResponses, err := s.client.InvokeContacts(ctx, mb.Address, []Call{{
		Name: "ContactCard/set",
		Args: map[string]any{
			"accountId": account.AccountID,
			"create": map[string]any{"card": map[string]any{
				"@type":          "Card",
				"version":        "1.0",
				"kind":           "individual",
				"name":           map[string]any{"full": name},
				"emails":         map[string]any{"e1": map[string]any{"address": email}},
				"addressBookIds": map[string]bool{bookID: true},
			}},
		},
		ID: "create",
	}})
	if err != nil {
		return nil, err
	}
	if err := methodError(setResponses[0]); err != nil {
		return nil, mapMethodError(err)
	}
	set, err := parseSet(setResponses[0], "ContactCard/set")
	if err != nil {
		return nil, err
	}
	if setErr, ok := set.NotCreated["card"]; ok {
		return nil, contactSetError(setErr)
	}
	var created struct {
		ID string `json:"id"`
	}
	if raw, ok := set.Created["card"]; !ok || json.Unmarshal(raw, &created) != nil || created.ID == "" {
		return nil, fmt.Errorf("%w: contact creation returned no id", ErrUpstream)
	}
	return &Contact{ID: created.ID, Name: name, Emails: []string{email}}, nil
}

// DeleteContact removes one address-book card.
func (s *Service) DeleteContact(ctx context.Context, mb *mail.Mailbox, contactID string) error {
	if err := ValidateID("contactId", contactID); err != nil {
		return err
	}
	account, err := s.account(ctx, mb)
	if err != nil {
		return err
	}
	responses, err := s.client.InvokeContacts(ctx, mb.Address, []Call{{
		Name: "ContactCard/set",
		Args: map[string]any{
			"accountId": account.AccountID,
			"destroy":   []string{contactID},
		},
	}})
	if err != nil {
		return err
	}
	if err := methodError(responses[0]); err != nil {
		return mapMethodError(err)
	}
	set, err := parseSet(responses[0], "ContactCard/set")
	if err != nil {
		return err
	}
	if setErr, ok := set.NotDestroyed[contactID]; ok {
		return contactSetError(setErr)
	}
	return nil
}

type contactCard struct {
	ID     string          `json:"id"`
	Name   json.RawMessage `json:"name"`
	Emails json.RawMessage `json:"emails"`
}

func (c contactCard) displayName() string {
	var name struct {
		Full       string `json:"full"`
		Components []struct {
			Value     string `json:"value"`
			SortOrder int    `json:"sortOrder"`
		} `json:"components"`
	}
	_ = json.Unmarshal(c.Name, &name)
	if full := strings.TrimSpace(name.Full); full != "" {
		return clip(full, maxContactNameLen)
	}
	components := append([]struct {
		Value     string `json:"value"`
		SortOrder int    `json:"sortOrder"`
	}{}, name.Components...)
	sort.SliceStable(components, func(i, j int) bool { return components[i].SortOrder < components[j].SortOrder })
	parts := make([]string, 0, len(components))
	for _, component := range components {
		if value := strings.TrimSpace(component.Value); value != "" {
			parts = append(parts, value)
		}
	}
	return clip(strings.Join(parts, " "), maxContactNameLen)
}

func (c contactCard) emailAddresses() []string {
	var mapped map[string]struct {
		Address string `json:"address"`
	}
	if err := json.Unmarshal(c.Emails, &mapped); err == nil {
		out := make([]string, 0, len(mapped))
		for _, entry := range mapped {
			out = append(out, entry.Address)
		}
		return normalizeContactEmails(out)
	}
	var list []json.RawMessage
	if err := json.Unmarshal(c.Emails, &list); err != nil {
		return nil
	}
	out := make([]string, 0, len(list))
	for _, raw := range list {
		var address string
		if json.Unmarshal(raw, &address) == nil {
			out = append(out, address)
			continue
		}
		var entry struct {
			Address string `json:"address"`
		}
		if json.Unmarshal(raw, &entry) == nil {
			out = append(out, entry.Address)
		}
	}
	return normalizeContactEmails(out)
}

func normalizeContactEmails(input []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, min(len(input), maxContactEmails))
	for _, address := range input {
		address = strings.TrimSpace(address)
		key := strings.ToLower(address)
		if address == "" || seen[key] || len(out) >= maxContactEmails {
			continue
		}
		seen[key] = true
		out = append(out, address)
	}
	return out
}

func contactSetError(setErr jmapSetError) error {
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
