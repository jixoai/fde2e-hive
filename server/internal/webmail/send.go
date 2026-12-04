package webmail

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	netmail "net/mail"
	"strings"
	"sync"
	"time"

	"github.com/jixoai/fde2e-hive/server/internal/mail"
)

const (
	maxRecipients         = 100
	maxAttachments        = 50
	sendStatusAttempts    = 5
	sendStatusBackoff     = 150 * time.Millisecond
	sentWriteAttempts     = 3
	sentWriteBackoff      = 150 * time.Millisecond
	sendRecordKeyMaxBytes = 128
)

type sendRecord struct {
	mu sync.Mutex // guards the deferred Sent retry below

	done   chan struct{}
	err    error
	result *SendResult

	accountID    string
	emailID      string
	submissionID string
	draftID      string
	sentID       string
	createdAt    time.Time
}

type sendOutcome struct {
	accountID string
	emailID   string
	draftID   string
	sentID    string
}

// Send creates a draft, submits it, and then explicitly writes the Sent copy.
// The client-supplied idempotency key makes retries safe: after a submission
// exists, retrying only repeats the Sent write and the status poll.
func (s *Service) Send(ctx context.Context, mb *mail.Mailbox, req SendRequest, idempotencyKey string, actor mail.Actor) (*SendResult, error) {
	key := strings.TrimSpace(idempotencyKey)
	if key == "" {
		key = strings.TrimSpace(req.RequestID)
	}
	if err := validateIdempotencyKey(key); err != nil {
		return nil, err
	}
	mapKey := mb.ID + "\x00" + key

	s.sendMu.Lock()
	s.purgeSendsLocked()
	entry, exists := s.sends[mapKey]
	if !exists {
		entry = &sendRecord{done: make(chan struct{}), createdAt: now()}
		s.sends[mapKey] = entry
	}
	s.sendMu.Unlock()

	if exists {
		select {
		case <-entry.done:
			return s.replaySend(ctx, mb, entry)
		case <-ctx.Done():
			return nil, fmt.Errorf("%w: %v", ErrUpstream, ctx.Err())
		}
	}

	if err := s.reserveDailySend(ctx, mb); err != nil {
		if errors.Is(err, ErrDailySendLimit) {
			s.auditSendFailure(ctx, mb, req, actor, err)
		}
		s.sendMu.Lock()
		entry.err = err
		close(entry.done)
		delete(s.sends, mapKey)
		s.sendMu.Unlock()
		return nil, err
	}

	result, outcome, err := s.doSend(ctx, mb, req, actor)
	if err != nil {
		// The submission was not accepted; give the reserved slot back.
		s.releaseDailySend(ctx, mb)
	}
	s.sendMu.Lock()
	if err != nil {
		entry.err = err
		close(entry.done)
		delete(s.sends, mapKey) // pre-submission failures may be retried
	} else {
		entry.result = result
		entry.accountID = outcome.accountID
		entry.emailID = outcome.emailID
		entry.submissionID = result.SubmissionID
		entry.draftID = outcome.draftID
		entry.sentID = outcome.sentID
		close(entry.done)
	}
	s.sendMu.Unlock()
	return result, err
}

// replaySend returns the cached result. If the submission succeeded but the
// Sent copy failed, the retry repeats only markSent and refresh, never
// EmailSubmission/set.
func (s *Service) replaySend(ctx context.Context, mb *mail.Mailbox, entry *sendRecord) (*SendResult, error) {
	entry.mu.Lock()
	defer entry.mu.Unlock()
	if entry.err != nil {
		return nil, entry.err
	}
	if entry.result == nil {
		return nil, fmt.Errorf("%w: missing send result", ErrUpstream)
	}
	if !entry.result.Sent && entry.emailID != "" && entry.sentID != "" {
		if err := s.markSent(ctx, mb.Address, entry.accountID, entry.emailID, entry.draftID, entry.sentID); err != nil {
			entry.result.SentError = sentErrorMessage(err)
		} else {
			entry.result.Sent = true
			entry.result.SentError = ""
		}
	}
	if entry.submissionID != "" {
		if status, err := s.pollSubmission(ctx, mb.Address, entry.accountID, entry.submissionID); err == nil && status != nil {
			entry.result.UndoStatus = status.UndoStatus
			entry.result.DeliveryStatus = status.DeliveryStatus
		}
	}
	result := cloneSendResult(entry.result)
	result.Duplicate = true
	return result, nil
}

func (s *Service) doSend(ctx context.Context, mb *mail.Mailbox, req SendRequest, actor mail.Actor) (*SendResult, sendOutcome, error) {
	recipients, err := s.validateSendRequest(mb, req)
	if err != nil {
		return nil, sendOutcome{}, err
	}

	account, err := s.account(ctx, mb)
	if err != nil {
		return nil, sendOutcome{}, err
	}
	responses, err := s.client.Invoke(ctx, mb.Address, []Call{
		{Name: "Identity/get", Args: map[string]any{"accountId": account.AccountID}},
		{Name: "Mailbox/get", Args: map[string]any{
			"accountId":  account.AccountID,
			"properties": mailboxProperties,
		}},
	})
	if err != nil {
		return nil, sendOutcome{}, err
	}
	identities, err := parseIdentityGet(responses[0])
	if err != nil {
		return nil, sendOutcome{}, fmt.Errorf("%w: %w", ErrSendFailed, err)
	}
	mailboxes, _, err := parseMailboxGet(responses[1])
	if err != nil {
		return nil, sendOutcome{}, err
	}
	identity := selectedIdentity(identities, req.IdentityID, mb.Address)
	if identity == nil {
		return nil, sendOutcome{}, Invalidf("identityId", "发件身份不存在")
	}
	if identity.ID == "" || identity.Email == "" {
		return nil, sendOutcome{}, fmt.Errorf("%w: 邮箱身份不可用", ErrSendFailed)
	}
	roles := mailboxRoles(mailboxes)
	draftID := roles["drafts"]
	sentID := roles["sent"]
	if draftID == "" || sentID == "" {
		return nil, sendOutcome{}, fmt.Errorf("%w: 邮箱缺少草稿箱或已发送文件夹", ErrMailboxRoleMissing)
	}

	create := buildEmailCreate(draftID, identity, recipients, req)
	setResponses, err := s.client.Invoke(ctx, mb.Address, []Call{
		{Name: "Email/set", Args: map[string]any{
			"accountId": account.AccountID,
			"create":    map[string]any{"draft": create},
		}},
	})
	if err != nil {
		return nil, sendOutcome{}, err
	}
	set, err := parseSet(setResponses[0], "Email/set")
	if err != nil {
		return nil, sendOutcome{}, err
	}
	if setErr, ok := set.NotCreated["draft"]; ok {
		mapped := sendSetError(setErr)
		s.auditSendFailure(ctx, mb, req, actor, mapped)
		return nil, sendOutcome{}, mapped
	}
	var created struct {
		ID string `json:"id"`
	}
	if raw, ok := set.Created["draft"]; !ok || json.Unmarshal(raw, &created) != nil || created.ID == "" {
		return nil, sendOutcome{}, fmt.Errorf("%w: draft creation returned no id", ErrSendFailed)
	}
	emailID := created.ID

	envelope := map[string]any{
		"mailFrom": map[string]any{"email": identity.Email},
		"rcptTo":   recipientEnvelope(recipients.Envelope),
	}
	subResponses, err := s.client.Invoke(ctx, mb.Address, []Call{
		{Name: "EmailSubmission/set", Args: map[string]any{
			"accountId": account.AccountID,
			"create": map[string]any{"sub1": map[string]any{
				"identityId": identity.ID,
				"emailId":    emailID,
				"envelope":   envelope,
			}},
		}},
	})
	if err != nil {
		return nil, sendOutcome{}, err
	}
	subSet, err := parseSet(subResponses[0], "EmailSubmission/set")
	if err != nil {
		return nil, sendOutcome{}, err
	}
	if setErr, ok := subSet.NotCreated["sub1"]; ok {
		mapped := submissionSetError(setErr)
		s.auditSendFailure(ctx, mb, req, actor, mapped)
		return nil, sendOutcome{}, mapped
	}
	var submission struct {
		ID         string `json:"id"`
		UndoStatus string `json:"undoStatus"`
	}
	if raw, ok := subSet.Created["sub1"]; !ok || json.Unmarshal(raw, &submission) != nil || submission.ID == "" {
		return nil, sendOutcome{}, fmt.Errorf("%w: submission returned no id", ErrSendFailed)
	}

	result := &SendResult{
		EmailID:      emailID,
		SubmissionID: submission.ID,
		UndoStatus:   submission.UndoStatus,
	}
	if status, pollErr := s.pollSubmission(ctx, mb.Address, account.AccountID, submission.ID); pollErr == nil && status != nil {
		result.UndoStatus = status.UndoStatus
		result.DeliveryStatus = status.DeliveryStatus
	} else if pollErr != nil && s.log != nil {
		s.log.Warn("webmail: submission status poll failed", "email", emailID, "error", pollErr)
	}

	if err := s.markSent(ctx, mb.Address, account.AccountID, emailID, draftID, sentID); err != nil {
		result.Sent = false
		result.SentError = sentErrorMessage(err)
		s.log.Warn("webmail: sent copy write failed", "email", emailID, "error", err)
	} else {
		result.Sent = true
	}

	// A composer draft saved earlier is a separate Email created by
	// POST /drafts. Once the submission exists the old snapshot must not stay
	// in Drafts as a duplicate. Best-effort: the message is already sent.
	if oldID := strings.TrimSpace(req.DraftID); oldID != "" && oldID != emailID {
		if err := s.destroyDraft(ctx, mb.Address, account.AccountID, draftID, oldID); err != nil {
			s.log.Warn("webmail: retire sent draft failed", "draft", oldID, "error", err)
		}
	}

	s.auditSend(ctx, mb, req, actor, result)
	return result, sendOutcome{accountID: account.AccountID, emailID: emailID, draftID: draftID, sentID: sentID}, nil
}

type parsedRecipients struct {
	To       []EmailAddress
	Cc       []EmailAddress
	Bcc      []EmailAddress
	Envelope []EmailAddress
}

func (s *Service) validateSendRequest(mb *mail.Mailbox, req SendRequest) (*parsedRecipients, error) {
	if req.AccountID != "" || req.Address != "" {
		return nil, Invalidf("accountId", "不接受客户端指定账号或邮箱地址")
	}
	if draftID := strings.TrimSpace(req.DraftID); draftID != "" {
		if err := ValidateID("draftId", draftID); err != nil {
			return nil, err
		}
	}
	total := len(req.To) + len(req.Cc) + len(req.Bcc)
	if total == 0 {
		return nil, Invalidf("to", "至少需要一个收件人")
	}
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
	envelope := append(append(append([]EmailAddress{}, to...), cc...), bcc...)
	if len(envelope) == 0 {
		return nil, Invalidf("to", "至少需要一个有效收件人")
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
	for i, messageID := range append(append([]string{}, req.InReplyTo...), req.References...) {
		if len(messageID) > 998 || strings.ContainsAny(messageID, "\r\n\x00") {
			return nil, Invalidf(fmt.Sprintf("references[%d]", i), "消息引用不合法")
		}
	}
	if strings.ContainsRune(req.Subject, 0) {
		return nil, Invalidf("subject", "主题含有非法字符")
	}
	if strings.ContainsRune(req.Text, 0) || strings.ContainsRune(req.HTML, 0) {
		return nil, Invalidf("body", "正文含有非法字符")
	}
	// bcc is intentionally included: recipients receive the message through
	// the envelope, while the header set is derived by the engine.
	return &parsedRecipients{To: to, Cc: cc, Bcc: bcc, Envelope: envelope}, nil
}

func parseRecipients(field string, inputs []AddressInput, seen map[string]bool) ([]EmailAddress, error) {
	out := make([]EmailAddress, 0, len(inputs))
	for i, input := range inputs {
		email := strings.TrimSpace(input.Email)
		if err := validateEmailAddress(email); err != nil {
			return nil, Invalidf(fmt.Sprintf("%s[%d].email", field, i), "邮箱地址不合法")
		}
		key := strings.ToLower(email)
		if seen[key] {
			continue
		}
		seen[key] = true
		name := strings.TrimSpace(strings.ReplaceAll(input.Name, "\x00", ""))
		name = strings.ReplaceAll(name, "\r", " ")
		name = strings.ReplaceAll(name, "\n", " ")
		name = clip(name, 128)
		out = append(out, EmailAddress{Name: name, Email: email})
	}
	return out, nil
}

func validateEmailAddress(email string) error {
	if email == "" || len(email) > 320 || strings.ContainsAny(email, "\r\n\x00") {
		return ErrInvalid
	}
	parsed, err := netmail.ParseAddress(email)
	if err != nil || parsed.Name != "" || !strings.EqualFold(parsed.Address, email) {
		return ErrInvalid
	}
	if strings.Count(email, "@") != 1 {
		return ErrInvalid
	}
	_, domain, _ := strings.Cut(email, "@")
	if domain == "" || !strings.Contains(domain, ".") {
		return ErrInvalid
	}
	return nil
}

func buildEmailCreate(draftID string, identity *Identity, recipients *parsedRecipients, req SendRequest) map[string]any {
	to, cc, bcc := recipients.To, recipients.Cc, recipients.Bcc
	create := map[string]any{
		"mailboxIds": map[string]bool{draftID: true},
		"keywords":   map[string]bool{"$draft": true},
		"from":       []EmailAddress{{Name: identity.Name, Email: identity.Email}},
		"subject":    clip(strings.ReplaceAll(strings.ReplaceAll(req.Subject, "\r", " "), "\n", " "), 1000),
	}
	if len(to) > 0 {
		create["to"] = to
	}
	if len(cc) > 0 {
		create["cc"] = cc
	}
	if len(bcc) > 0 {
		create["bcc"] = bcc
	}
	text := req.Text
	html := req.HTML
	if text == "" && html == "" {
		text = ""
	}
	bodyValues := map[string]any{}
	textBody := []map[string]any{}
	htmlBody := []map[string]any{}
	if text != "" || html == "" {
		bodyValues["text"] = map[string]any{"value": text}
		textBody = append(textBody, map[string]any{"partId": "text", "type": "text/plain"})
	}
	if html != "" {
		bodyValues["html"] = map[string]any{"value": html}
		htmlBody = append(htmlBody, map[string]any{"partId": "html", "type": "text/html"})
	}
	create["bodyValues"] = bodyValues
	if len(textBody) > 0 {
		create["textBody"] = textBody
	}
	if len(htmlBody) > 0 {
		create["htmlBody"] = htmlBody
	}

	if len(req.Attachments) > 0 {
		attachments := make([]map[string]any, 0, len(req.Attachments))
		for i, input := range req.Attachments {
			attachment := map[string]any{
				"blobId":      input.BlobID,
				"type":        normalizeContentType(input.Type),
				"name":        attachmentName(input.Name, i),
				"disposition": "attachment",
			}
			attachments = append(attachments, attachment)
		}
		create["attachments"] = attachments
	}
	if len(req.InReplyTo) > 0 {
		create["inReplyTo"] = req.InReplyTo
	}
	if len(req.References) > 0 {
		create["references"] = req.References
	}
	return create
}

func recipientEnvelope(recipients []EmailAddress) []map[string]any {
	out := make([]map[string]any, 0, len(recipients))
	for _, recipient := range recipients {
		out = append(out, map[string]any{"email": recipient.Email})
	}
	return out
}

func attachmentName(name string, index int) string {
	if strings.TrimSpace(name) == "" {
		return fmt.Sprintf("attachment-%d", index+1)
	}
	return sanitizeFilename(name)
}

func (s *Service) markSent(ctx context.Context, address, accountID, emailID, draftID, sentID string) error {
	if emailID == "" || sentID == "" {
		return fmt.Errorf("%w: missing email or sent mailbox", ErrSendFailed)
	}
	patch := map[string]any{
		"mailboxIds/" + sentID: true,
		"keywords/$draft":      nil,
		"keywords/$sent":       true,
	}
	if draftID != "" && draftID != sentID {
		patch["mailboxIds/"+draftID] = nil
	}
	var lastErr error
	for attempt := 0; attempt < sentWriteAttempts; attempt++ {
		if attempt > 0 {
			select {
			case <-time.After(sentWriteBackoff):
			case <-ctx.Done():
				return lastErr
			}
		}
		err := s.updateEmail(ctx, address, accountID, emailID, patch)
		if err == nil {
			return nil
		}
		lastErr = err
		if errors.Is(err, ErrNotFound) || errors.Is(err, ErrInvalid) {
			return err
		}
	}
	return lastErr
}

// submissionResult is the subset of EmailSubmission/get used by the BFF.
type submissionResult struct {
	UndoStatus     string
	DeliveryStatus map[string]DeliveryStatus
}

func (s *Service) pollSubmission(ctx context.Context, address, accountID, submissionID string) (*submissionResult, error) {
	if submissionID == "" {
		return nil, nil
	}
	var lastErr error
	for attempt := 0; attempt < sendStatusAttempts; attempt++ {
		if attempt > 0 {
			select {
			case <-time.After(sendStatusBackoff):
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		responses, err := s.client.Invoke(ctx, address, []Call{
			{Name: "EmailSubmission/get", Args: map[string]any{
				"accountId": accountID,
				"ids":       []string{submissionID},
			}},
		})
		if err != nil {
			lastErr = err
			continue
		}
		resp := responses[0]
		if resp.Name == "error" {
			lastErr = mapMethodError(methodError(resp))
			continue
		}
		if resp.Name != "EmailSubmission/get" {
			lastErr = fmt.Errorf("%w: expected EmailSubmission/get", ErrUpstream)
			continue
		}
		var payload jmapSubmissionGet
		if err := json.Unmarshal(resp.Args, &payload); err != nil {
			lastErr = fmt.Errorf("%w: decode submission: %v", ErrUpstream, err)
			continue
		}
		if len(payload.List) == 0 {
			return nil, nil
		}
		submission := payload.List[0]
		result := &submissionResult{UndoStatus: submission.UndoStatus}
		if len(submission.DeliveryStatus) > 0 {
			result.DeliveryStatus = make(map[string]DeliveryStatus, len(submission.DeliveryStatus))
			for recipient, status := range submission.DeliveryStatus {
				result.DeliveryStatus[recipient] = DeliveryStatus{
					Delivered: status.Delivered,
					SMTPReply: status.SMTPReply,
					Displayed: status.Displayed,
				}
			}
		}
		if submission.UndoStatus == "final" || len(result.DeliveryStatus) > 0 {
			return result, nil
		}
	}
	if lastErr != nil {
		return nil, lastErr
	}
	return nil, nil
}

func sendSetError(setErr jmapSetError) error {
	mapped := mapSetError(setErr)
	if errors.Is(mapped, ErrInvalid) || errors.Is(mapped, ErrTooLarge) || errors.Is(mapped, ErrNotFound) || errors.Is(mapped, ErrAuth) {
		return mapped
	}
	return fmt.Errorf("%w: %s", ErrSendFailed, setErr.Description)
}

func submissionSetError(setErr jmapSetError) error {
	switch setErr.Type {
	case "invalidRecipients", "invalidProperties", "invalidArguments":
		return fmt.Errorf("%w: %s", ErrInvalid, setErr.Description)
	case "forbidden", "accountNotFound", "accountReadOnly":
		return fmt.Errorf("%w: %s", ErrAuth, setErr.Description)
	case "overQuota", "tooLarge":
		return fmt.Errorf("%w: %s", ErrTooLarge, setErr.Description)
	default:
		return fmt.Errorf("%w: %s", ErrSendFailed, setErr.Description)
	}
}

func sentErrorMessage(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, ErrNotFound):
		return "邮件已发送，但在已发送文件夹中未找到该邮件"
	case errors.Is(err, ErrTooLarge):
		return "邮件已发送，但邮件过大，无法写入已发送文件夹"
	default:
		return "邮件已发送，但写入已发送文件夹失败，请稍后重试"
	}
}

func validateIdempotencyKey(key string) error {
	if key == "" {
		return Invalidf("requestId", "缺少幂等键 requestId 或 Idempotency-Key")
	}
	if len(key) > sendRecordKeyMaxBytes {
		return Invalidf("requestId", "幂等键过长")
	}
	for _, r := range key {
		if r < 0x21 || r > 0x7e {
			return Invalidf("requestId", "幂等键只能使用可见 ASCII 字符")
		}
	}
	return nil
}

func cloneSendResult(in *SendResult) *SendResult {
	if in == nil {
		return nil
	}
	out := *in
	if in.DeliveryStatus != nil {
		out.DeliveryStatus = make(map[string]DeliveryStatus, len(in.DeliveryStatus))
		for recipient, status := range in.DeliveryStatus {
			out.DeliveryStatus[recipient] = status
		}
	}
	out.Duplicate = false
	return &out
}

func (s *Service) purgeSendsLocked() {
	cutoff := now().Add(-sendRecordTTL)
	for key, entry := range s.sends {
		select {
		case <-entry.done:
			if entry.createdAt.Before(cutoff) {
				delete(s.sends, key)
			}
		default:
		}
	}
}

func (s *Service) auditSend(ctx context.Context, mb *mail.Mailbox, req SendRequest, actor mail.Actor, result *SendResult) {
	if s.mailSvc == nil {
		return
	}
	severity := "info"
	if !result.Sent {
		severity = "warning"
	}
	meta := map[string]any{
		"mailboxId":       mb.ID,
		"emailId":         result.EmailID,
		"submissionId":    result.SubmissionID,
		"rcptTo":          recipientEmails(req),
		"attachmentCount": len(req.Attachments),
		"sent":            result.Sent,
		"result":          sendAuditResult(result),
	}
	if reply := firstSMTPReply(result.DeliveryStatus); reply != "" {
		meta["smtpReply"] = reply
	}
	summary := "发送邮件：" + clip(subjectForAudit(req.Subject), 80)
	if err := s.mailSvc.RecordAuditWithSeverity(ctx, actor, "mail.webmail.send", summary, mb.ID, severity, meta); err != nil && s.log != nil {
		s.log.Warn("webmail: send audit failed", "mailbox", mb.ID, "error", err)
	}
}

func (s *Service) auditSendFailure(ctx context.Context, mb *mail.Mailbox, req SendRequest, actor mail.Actor, cause error) {
	if s.mailSvc == nil {
		return
	}
	reason := "send_failed"
	switch {
	case errors.Is(cause, ErrInvalid):
		reason = "invalid"
	case errors.Is(cause, ErrTooLarge):
		reason = "too_large"
	case errors.Is(cause, ErrAuth):
		reason = "auth"
	case errors.Is(cause, ErrUpstream):
		reason = "upstream"
	case errors.Is(cause, ErrDailySendLimit):
		reason = "daily_limit"
	}
	meta := map[string]any{
		"mailboxId":       mb.ID,
		"rcptTo":          recipientEmails(req),
		"attachmentCount": len(req.Attachments),
		"result":          "failed",
		"reason":          reason,
	}
	summary := "发送邮件失败：" + clip(subjectForAudit(req.Subject), 80)
	if err := s.mailSvc.RecordAuditWithSeverity(ctx, actor, "mail.webmail.send.fail", summary, mb.ID, "warning", meta); err != nil && s.log != nil {
		s.log.Warn("webmail: send failure audit failed", "mailbox", mb.ID, "error", err)
	}
}

func sendAuditResult(result *SendResult) string {
	if result.Sent {
		return "sent"
	}
	return "submitted-sent-write-failed"
}

func recipientEmails(req SendRequest) []string {
	out := make([]string, 0, len(req.To)+len(req.Cc)+len(req.Bcc))
	for _, group := range [][]AddressInput{req.To, req.Cc, req.Bcc} {
		for _, input := range group {
			email := strings.TrimSpace(input.Email)
			if email != "" {
				out = append(out, email)
			}
		}
	}
	return out
}

func firstSMTPReply(statuses map[string]DeliveryStatus) string {
	for _, status := range statuses {
		if status.SMTPReply != "" {
			return status.SMTPReply
		}
	}
	return ""
}

func subjectForAudit(subject string) string {
	subject = strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(subject, "\r", " "), "\n", " "))
	if subject == "" {
		return "(无主题)"
	}
	return subject
}
