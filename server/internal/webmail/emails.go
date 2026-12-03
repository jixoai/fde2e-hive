package webmail

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"

	"github.com/jixoai/fde2e-hive/server/internal/mail"
)

// EmailQuery is the list filter accepted by the BFF.
type EmailQuery struct {
	MailboxID string
	Position  int
	Limit     int
	Search    string
	ThreadID  string
	Unread    bool
	Starred   bool
}

var summaryProperties = []string{
	"id", "threadId", "mailboxIds", "keywords", "size", "receivedAt", "sentAt",
	"subject", "preview", "hasAttachment", "from", "to", "cc", "bcc",
}

var detailProperties = append(append([]string{}, summaryProperties...),
	"replyTo", "messageId", "inReplyTo", "references", "textBody", "htmlBody", "bodyValues", "attachments")

var detailBodyProperties = []string{
	"partId", "blobId", "size", "name", "type", "charset", "disposition", "cid",
}

// maxBodyValueBytes bounds each text/html value returned to the BFF. Larger
// bodies are marked truncated by the engine.
const maxBodyValueBytes = 512 << 10

// Emails lists headers in one mailbox (or the whole account for search).
func (s *Service) Emails(ctx context.Context, mb *mail.Mailbox, q EmailQuery) (*EmailList, error) {
	account, err := s.account(ctx, mb)
	if err != nil {
		return nil, err
	}
	if q.Position < 0 {
		q.Position = 0
	}
	limit := q.Limit
	if limit <= 0 {
		limit = DefaultPageSize
	}
	if limit > MaxPageSize {
		limit = MaxPageSize
	}
	q.Search = strings.TrimSpace(q.Search)
	if q.ThreadID != "" {
		if err := ValidateID("thread", q.ThreadID); err != nil {
			return nil, err
		}
		return s.listThread(ctx, mb, account.AccountID, q)
	}
	if q.MailboxID != "" {
		if err := ValidateID("mailbox", q.MailboxID); err != nil {
			return nil, err
		}
	}

	filter := map[string]any{}
	if q.MailboxID != "" {
		filter["inMailbox"] = q.MailboxID
	}
	if q.Unread {
		filter["notKeyword"] = "$seen"
	}
	if q.Starred {
		filter["hasKeyword"] = "$flagged"
	}
	if q.Search != "" {
		filter["text"] = q.Search
	}

	args := map[string]any{
		"accountId":       account.AccountID,
		"position":        q.Position,
		"limit":           limit,
		"calculateTotal":  true,
		"collapseThreads": false,
		"sort": []map[string]any{{
			"property":    "receivedAt",
			"isAscending": false,
		}},
	}
	if len(filter) > 0 {
		args["filter"] = filter
	}
	responses, err := s.client.Invoke(ctx, mb.Address, []Call{
		{Name: "Email/query", Args: args},
	})
	if err != nil {
		return nil, err
	}
	query, err := parseEmailQuery(responses[0])
	if err != nil {
		return nil, err
	}

	emails, state, err := s.fetchEmailsByID(ctx, mb.Address, account.AccountID, query.IDs, summaryProperties)
	if err != nil {
		return nil, err
	}
	items := make([]EmailSummary, 0, len(query.IDs))
	for _, id := range query.IDs {
		if email, ok := emails[id]; ok {
			items = append(items, toSummary(email))
		}
	}
	return &EmailList{
		Items:      items,
		Total:      query.Total,
		Position:   query.Position,
		Limit:      limit,
		QueryState: query.QueryState,
		State:      state,
	}, nil
}

func (s *Service) listThread(ctx context.Context, mb *mail.Mailbox, accountID string, q EmailQuery) (*EmailList, error) {
	responses, err := s.client.Invoke(ctx, mb.Address, []Call{
		{Name: "Thread/get", Args: map[string]any{
			"accountId": accountID,
			"ids":       []string{q.ThreadID},
		}},
	})
	if err != nil {
		return nil, err
	}
	resp := responses[0]
	if resp.Name == "error" {
		return nil, mapMethodError(methodError(resp))
	}
	if resp.Name != "Thread/get" {
		return nil, fmt.Errorf("%w: expected Thread/get, got %s", ErrUpstream, resp.Name)
	}
	var thread jmapThreadGet
	if err := json.Unmarshal(resp.Args, &thread); err != nil {
		return nil, fmt.Errorf("%w: decode thread: %v", ErrUpstream, err)
	}
	var ids []string
	for _, item := range thread.List {
		if item.ID == q.ThreadID {
			ids = item.EmailIDs
			break
		}
	}
	if len(ids) > 500 {
		// JMAP maxObjectsInGet is 500; a pathological thread must not turn a
		// single read into an unbounded engine request.
		ids = ids[:500]
	}
	if len(ids) == 0 {
		return &EmailList{Items: []EmailSummary{}, Position: q.Position, Limit: q.Limit}, nil
	}
	emails, state, err := s.fetchEmailsByID(ctx, mb.Address, accountID, ids, summaryProperties)
	if err != nil {
		return nil, err
	}
	items := make([]EmailSummary, 0, len(ids))
	for _, id := range ids {
		if email, ok := emails[id]; ok {
			items = append(items, toSummary(email))
		}
	}
	return &EmailList{
		Items:    items,
		Total:    len(items),
		Position: q.Position,
		Limit:    q.Limit,
		State:    state,
	}, nil
}

func (s *Service) fetchEmailsByID(ctx context.Context, address, accountID string, ids, properties []string) (map[string]jmapEmail, string, error) {
	if ids == nil {
		ids = []string{}
	}
	responses, err := s.client.Invoke(ctx, address, []Call{
		{Name: "Email/get", Args: map[string]any{
			"accountId":  accountID,
			"ids":        ids,
			"properties": properties,
		}},
	})
	if err != nil {
		return nil, "", err
	}
	resp := responses[0]
	if resp.Name == "error" {
		return nil, "", mapMethodError(methodError(resp))
	}
	if resp.Name != "Email/get" {
		return nil, "", fmt.Errorf("%w: expected Email/get, got %s", ErrUpstream, resp.Name)
	}
	var payload jmapEmailGet
	if err := json.Unmarshal(resp.Args, &payload); err != nil {
		return nil, "", fmt.Errorf("%w: decode emails: %v", ErrUpstream, err)
	}
	out := make(map[string]jmapEmail, len(payload.List))
	for _, email := range payload.List {
		out[email.ID] = email
	}
	return out, payload.State, nil
}

func parseEmailQuery(resp MethodResponse) (*jmapEmailQuery, error) {
	if resp.Name == "error" {
		return nil, mapMethodError(methodError(resp))
	}
	if resp.Name != "Email/query" {
		return nil, fmt.Errorf("%w: expected Email/query, got %s", ErrUpstream, resp.Name)
	}
	var payload jmapEmailQuery
	if err := json.Unmarshal(resp.Args, &payload); err != nil {
		return nil, fmt.Errorf("%w: decode email query: %v", ErrUpstream, err)
	}
	return &payload, nil
}

// Email returns one sanitized message. The engine HTML is never returned raw.
// allowRemoteImages is the user's explicit opt-in: remote http(s) images are
// then kept instead of being replaced by a data-blocked-src placeholder.
func (s *Service) Email(ctx context.Context, mb *mail.Mailbox, id string, allowRemoteImages bool) (*EmailDetail, error) {
	if err := ValidateID("id", id); err != nil {
		return nil, err
	}
	account, err := s.account(ctx, mb)
	if err != nil {
		return nil, err
	}
	responses, err := s.client.Invoke(ctx, mb.Address, []Call{
		{Name: "Email/get", Args: map[string]any{
			"accountId":           account.AccountID,
			"ids":                 []string{id},
			"properties":          detailProperties,
			"bodyProperties":      detailBodyProperties,
			"fetchTextBodyValues": true,
			"fetchHTMLBodyValues": true,
			"maxBodyValueBytes":   maxBodyValueBytes,
		}},
	})
	if err != nil {
		return nil, err
	}
	resp := responses[0]
	if resp.Name == "error" {
		return nil, mapMethodError(methodError(resp))
	}
	if resp.Name != "Email/get" {
		return nil, fmt.Errorf("%w: expected Email/get, got %s", ErrUpstream, resp.Name)
	}
	var payload jmapEmailGet
	if err := json.Unmarshal(resp.Args, &payload); err != nil {
		return nil, fmt.Errorf("%w: decode email: %v", ErrUpstream, err)
	}
	if len(payload.List) == 0 {
		return nil, ErrNotFound
	}
	email := payload.List[0]
	attachments := make([]Attachment, 0, len(email.Attachments))
	cidToBlob := make(map[string]string, len(email.Attachments))
	for _, part := range email.Attachments {
		att := Attachment{
			PartID:      part.PartID,
			BlobID:      part.BlobID,
			Name:        part.Name,
			Type:        part.Type,
			Size:        part.Size,
			Charset:     part.Charset,
			Disposition: part.Disposition,
			CID:         part.CID,
			DownloadURL: attachmentURL(part.BlobID, part.Name, part.Type, false),
		}
		if part.Name == "" {
			att.Name = "attachment"
		}
		attachments = append(attachments, att)
		if part.CID != "" && part.BlobID != "" {
			cid := normalizeCID(part.CID)
			cidToBlob[cid] = part.BlobID
			cidToBlob[strings.ToLower(cid)] = part.BlobID
		}
	}

	htmlValue, htmlTruncated := joinBodyValues(email.HTMLBody, email.BodyValues)
	textValue, _ := joinBodyValues(email.TextBody, email.BodyValues)
	sanitized := SanitizeHTML(htmlValue, func(cid string) (string, bool) {
		blobID, ok := cidToBlob[cid]
		if !ok {
			blobID, ok = cidToBlob[strings.ToLower(cid)]
		}
		if !ok || blobID == "" {
			return "", false
		}
		return attachmentURL(blobID, cid, "", true), true
	}, SanitizeOptions{
		AllowRemoteImages: allowRemoteImages,
		RemoteImageProxy: func(raw string) (string, bool) {
			return "/api/mail/webmail/images?url=" + url.QueryEscape(raw), true
		},
	})

	return &EmailDetail{
		ID:            email.ID,
		ThreadID:      email.ThreadID,
		MailboxIDs:    nonNilBoolMap(email.MailboxIDs),
		Keywords:      nonNilBoolMap(email.Keywords),
		Size:          email.Size,
		ReceivedAt:    email.ReceivedAt,
		SentAt:        email.SentAt,
		Subject:       email.Subject,
		Preview:       email.Preview,
		HasAttachment: email.HasAttachment,
		From:          addresses(email.From),
		To:            addresses(email.To),
		Cc:            addresses(email.Cc),
		Bcc:           addresses(email.Bcc),
		ReplyTo:       addresses(email.ReplyTo),
		MessageID:     email.MessageID,
		InReplyTo:     email.InReplyTo,
		References:    email.References,
		Text:          textValue,
		HTML:          sanitized.HTML,
		HTMLTruncated: htmlTruncated,
		RemoteImages: RemoteImagesInfo{
			BlockedCount: sanitized.BlockedImages,
			Allowed:      allowRemoteImages,
		},
		Attachments: attachments,
	}, nil
}

// SetKeywords flips only the two UI whitelisted keywords.
func (s *Service) SetKeywords(ctx context.Context, mb *mail.Mailbox, id string, changes map[string]bool) (map[string]bool, error) {
	if err := ValidateID("id", id); err != nil {
		return nil, err
	}
	if len(changes) == 0 {
		return nil, Invalidf("keywords", "至少提供一个关键字")
	}
	allowed := map[string]bool{"$seen": true, "$flagged": true}
	patch := map[string]any{}
	for keyword, value := range changes {
		if !allowed[keyword] {
			return nil, Invalidf("keywords", "不支持修改关键字 %s", keyword)
		}
		if value {
			patch["keywords/"+keyword] = true
		} else {
			patch["keywords/"+keyword] = nil
		}
	}
	account, err := s.account(ctx, mb)
	if err != nil {
		return nil, err
	}
	if err := s.updateEmail(ctx, mb.Address, account.AccountID, id, patch); err != nil {
		return nil, err
	}
	return changes, nil
}

// Move replaces the email's mailbox set with the target mailbox.
func (s *Service) Move(ctx context.Context, mb *mail.Mailbox, id, mailboxID string) error {
	if err := ValidateID("id", id); err != nil {
		return err
	}
	if err := ValidateID("mailboxId", mailboxID); err != nil {
		return err
	}
	account, err := s.account(ctx, mb)
	if err != nil {
		return err
	}
	mailboxes, _, err := s.fetchMailboxes(ctx, mb.Address, account.AccountID)
	if err != nil {
		return err
	}
	targetExists := false
	for _, item := range mailboxes {
		if item.ID == mailboxID {
			targetExists = true
			break
		}
	}
	if !targetExists {
		return ErrNotFound
	}
	emails, _, err := s.fetchEmailsByID(ctx, mb.Address, account.AccountID, []string{id}, []string{"id", "mailboxIds"})
	if err != nil {
		return err
	}
	email, ok := emails[id]
	if !ok {
		return ErrNotFound
	}
	patch := map[string]any{"mailboxIds/" + mailboxID: true}
	for existing := range email.MailboxIDs {
		if existing != mailboxID {
			patch["mailboxIds/"+existing] = nil
		}
	}
	return s.updateEmail(ctx, mb.Address, account.AccountID, id, patch)
}

func (s *Service) updateEmail(ctx context.Context, address, accountID, id string, patch map[string]any) error {
	responses, err := s.client.Invoke(ctx, address, []Call{
		{Name: "Email/set", Args: map[string]any{
			"accountId": accountID,
			"update":    map[string]any{id: patch},
		}},
	})
	if err != nil {
		return err
	}
	set, err := parseSet(responses[0], "Email/set")
	if err != nil {
		return err
	}
	if setErr, ok := set.NotUpdated[id]; ok {
		return mapSetError(setErr)
	}
	return nil
}

func parseSet(resp MethodResponse, method string) (*jmapSetResponse, error) {
	if resp.Name == "error" {
		return nil, mapMethodError(methodError(resp))
	}
	if resp.Name != method {
		return nil, fmt.Errorf("%w: expected %s, got %s", ErrUpstream, method, resp.Name)
	}
	var payload jmapSetResponse
	if err := json.Unmarshal(resp.Args, &payload); err != nil {
		return nil, fmt.Errorf("%w: decode %s: %v", ErrUpstream, method, err)
	}
	return &payload, nil
}

func mapSetError(err jmapSetError) error {
	switch err.Type {
	case "notFound":
		return fmt.Errorf("%w: %s", ErrNotFound, err.Description)
	case "invalidProperties", "invalidArguments", "tooManyKeywords", "tooManyMailboxes":
		return fmt.Errorf("%w: %s", ErrInvalid, err.Description)
	case "forbidden", "accountNotFound", "accountReadOnly":
		return fmt.Errorf("%w: %s", ErrAuth, err.Description)
	case "overQuota", "tooLarge":
		return fmt.Errorf("%w: %s", ErrTooLarge, err.Description)
	case "rateLimit":
		return fmt.Errorf("%w: %s", ErrRateLimited, err.Description)
	default:
		return fmt.Errorf("%w: %s", ErrUpstream, err.Type)
	}
}

func toSummary(email jmapEmail) EmailSummary {
	return EmailSummary{
		ID:            email.ID,
		ThreadID:      email.ThreadID,
		MailboxIDs:    nonNilBoolMap(email.MailboxIDs),
		Keywords:      nonNilBoolMap(email.Keywords),
		Size:          email.Size,
		ReceivedAt:    email.ReceivedAt,
		SentAt:        email.SentAt,
		Subject:       email.Subject,
		Preview:       email.Preview,
		HasAttachment: email.HasAttachment,
		From:          addresses(email.From),
		To:            addresses(email.To),
		Cc:            addresses(email.Cc),
		Bcc:           addresses(email.Bcc),
	}
}

func addresses(in []EmailAddress) []EmailAddress {
	if in == nil {
		return []EmailAddress{}
	}
	return in
}

func nonNilBoolMap(in map[string]bool) map[string]bool {
	if in == nil {
		return map[string]bool{}
	}
	return in
}

func joinBodyValues(parts []jmapEmailBodyPart, values map[string]jmapBodyValue) (string, bool) {
	var out strings.Builder
	truncated := false
	for _, part := range parts {
		value, ok := values[part.PartID]
		if !ok {
			continue
		}
		if value.IsTruncated {
			truncated = true
		}
		out.WriteString(value.Value)
	}
	return out.String(), truncated
}

func attachmentURL(blobID, name, contentType string, inline bool) string {
	q := url.Values{}
	q.Set("blobId", blobID)
	if name != "" {
		q.Set("name", name)
	}
	if contentType != "" {
		q.Set("type", contentType)
	}
	if inline {
		q.Set("inline", "1")
	}
	return "/api/mail/webmail/attachments?" + q.Encode()
}

func normalizeCID(cid string) string {
	cid = strings.TrimSpace(cid)
	cid = strings.TrimPrefix(cid, "<")
	cid = strings.TrimSuffix(cid, ">")
	if decoded, err := url.QueryUnescape(cid); err == nil {
		cid = decoded
	}
	return cid
}
