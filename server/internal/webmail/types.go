package webmail

import (
	"encoding/json"
	"time"
)

// ---------------------------------------------------------------------------
// API DTOs (the browser contract). JMAP ids are opaque strings and are passed
// through without parsing.
// ---------------------------------------------------------------------------

// EmailAddress is a JMAP address object.
type EmailAddress struct {
	Name  string `json:"name"`
	Email string `json:"email"`
}

// MailboxInfo is one engine mailbox with its counters.
type MailboxInfo struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	Role           string `json:"role,omitempty"`
	ParentID       string `json:"parentId,omitempty"`
	SortOrder      int    `json:"sortOrder"`
	TotalEmails    int64  `json:"totalEmails"`
	UnreadEmails   int64  `json:"unreadEmails"`
	TotalThreads   int64  `json:"totalThreads"`
	UnreadThreads  int64  `json:"unreadThreads"`
	MayReadItems   bool   `json:"mayReadItems"`
	MayAddItems    bool   `json:"mayAddItems"`
	MayRemoveItems bool   `json:"mayRemoveItems"`
	IsSubscribed   bool   `json:"isSubscribed"`
}

// MailboxList is the mailboxes endpoint payload.
type MailboxList struct {
	Items []MailboxInfo `json:"items"`
	State string        `json:"state"`
}

// Quota is the engine quota for the mailbox account.
type Quota struct {
	UsedBytes   int64   `json:"usedBytes"`
	LimitBytes  int64   `json:"limitBytes"`
	UsedPercent float64 `json:"usedPercent"`
}

// SendQuota is the per-mailbox daily outbound budget. Limit=0 means the
// deployment disabled the cap and the field is omitted from SessionInfo.
type SendQuota struct {
	Limit     int    `json:"limit"`
	Used      int    `json:"used"`
	Remaining int    `json:"remaining"`
	ResetsAt  string `json:"resetsAt"`
}

// Identity is one JMAP identity (account-local id; never a global identifier).
type Identity struct {
	ID            string         `json:"id"`
	Name          string         `json:"name"`
	Email         string         `json:"email"`
	ReplyTo       []EmailAddress `json:"replyTo,omitempty"`
	Bcc           []EmailAddress `json:"bcc,omitempty"`
	TextSignature string         `json:"textSignature,omitempty"`
	HTMLSignature string         `json:"htmlSignature,omitempty"`
	MayDelete     bool           `json:"mayDelete"`
}

// SessionCapabilities publishes the limits the browser needs for pre-checks.
type SessionCapabilities struct {
	MaxSizeUpload              int64 `json:"maxSizeUpload"`
	MaxSizeAttachmentsPerEmail int64 `json:"maxSizeAttachmentsPerEmail"`
	MaxSizeRequest             int64 `json:"maxSizeRequest"`
	MaxConcurrentRequests      int   `json:"maxConcurrentRequests"`
	MaxCallsInRequest          int   `json:"maxCallsInRequest"`
}

// SessionInfo is GET /api/mail/webmail/session.
type SessionInfo struct {
	Address      string              `json:"address"`
	DisplayName  string              `json:"displayName"`
	Status       string              `json:"status"`
	FollowsHive  bool                `json:"followsHive"`
	Quota        *Quota              `json:"quota,omitempty"`
	SendQuota    *SendQuota          `json:"sendQuota,omitempty"`
	Identity     Identity            `json:"identity"`
	Roles        map[string]string   `json:"roles"`
	Capabilities SessionCapabilities `json:"capabilities"`
}

// EmailSummary is one list row (headers only; no body).
type EmailSummary struct {
	ID            string          `json:"id"`
	ThreadID      string          `json:"threadId"`
	MailboxIDs    map[string]bool `json:"mailboxIds"`
	Keywords      map[string]bool `json:"keywords"`
	Size          int64           `json:"size"`
	ReceivedAt    string          `json:"receivedAt"`
	SentAt        string          `json:"sentAt,omitempty"`
	Subject       string          `json:"subject"`
	Preview       string          `json:"preview"`
	HasAttachment bool            `json:"hasAttachment"`
	From          []EmailAddress  `json:"from"`
	To            []EmailAddress  `json:"to"`
	Cc            []EmailAddress  `json:"cc,omitempty"`
	Bcc           []EmailAddress  `json:"bcc,omitempty"`
}

// EmailList is GET /api/mail/webmail/emails.
type EmailList struct {
	Items      []EmailSummary `json:"items"`
	Total      int            `json:"total"`
	Position   int            `json:"position"`
	Limit      int            `json:"limit"`
	QueryState string         `json:"queryState"`
	State      string         `json:"state"`
}

// Attachment is one downloadable part. The URL is a BFF path, never a Stalwart
// public URL.
type Attachment struct {
	PartID      string `json:"partId,omitempty"`
	BlobID      string `json:"blobId"`
	Name        string `json:"name"`
	Type        string `json:"type"`
	Size        int64  `json:"size"`
	Charset     string `json:"charset,omitempty"`
	Disposition string `json:"disposition,omitempty"`
	CID         string `json:"cid,omitempty"`
	DownloadURL string `json:"downloadUrl"`
}

// RemoteImagesInfo tells the browser whether remote images were blocked and
// whether this response was rendered with the user's explicit opt-in.
type RemoteImagesInfo struct {
	BlockedCount int  `json:"blockedCount"`
	Allowed      bool `json:"allowed"`
}

// EmailDetail is GET /api/mail/webmail/emails/{id}. Summary fields are repeated
// instead of embedded because huma does not flatten anonymous embedded structs
// into the OpenAPI schema.
type EmailDetail struct {
	ID            string           `json:"id"`
	ThreadID      string           `json:"threadId"`
	MailboxIDs    map[string]bool  `json:"mailboxIds"`
	Keywords      map[string]bool  `json:"keywords"`
	Size          int64            `json:"size"`
	ReceivedAt    string           `json:"receivedAt"`
	SentAt        string           `json:"sentAt,omitempty"`
	Subject       string           `json:"subject"`
	Preview       string           `json:"preview"`
	HasAttachment bool             `json:"hasAttachment"`
	From          []EmailAddress   `json:"from"`
	To            []EmailAddress   `json:"to"`
	Cc            []EmailAddress   `json:"cc,omitempty"`
	Bcc           []EmailAddress   `json:"bcc,omitempty"`
	ReplyTo       []EmailAddress   `json:"replyTo,omitempty"`
	MessageID     []string         `json:"messageId,omitempty"`
	InReplyTo     []string         `json:"inReplyTo,omitempty"`
	References    []string         `json:"references,omitempty"`
	Text          string           `json:"text"`
	HTML          string           `json:"html"`
	HTMLTruncated bool             `json:"htmlTruncated"`
	RemoteImages  RemoteImagesInfo `json:"remoteImages"`
	Attachments   []Attachment     `json:"attachments"`
}

// AddressInput is one recipient supplied by the composer.
type AddressInput struct {
	Name  string `json:"name,omitempty" maxLength:"128"`
	Email string `json:"email" maxLength:"320"`
}

// AttachmentInput references a blob uploaded through the attachments endpoint.
type AttachmentInput struct {
	BlobID string `json:"blobId" maxLength:"256"`
	Name   string `json:"name,omitempty" maxLength:"255"`
	Type   string `json:"type,omitempty" maxLength:"200"`
	Size   int64  `json:"size,omitempty" minimum:"0"`
}

// SendRequest is POST /api/mail/webmail/send.
type SendRequest struct {
	RequestID   string            `json:"requestId,omitempty"`
	IdentityID  string            `json:"identityId,omitempty"`
	DraftID     string            `json:"draftId,omitempty" maxLength:"256" doc:"先前保存的草稿 id；发送成功后删除"`
	To          []AddressInput    `json:"to,omitempty"`
	Cc          []AddressInput    `json:"cc,omitempty"`
	Bcc         []AddressInput    `json:"bcc,omitempty"`
	Subject     string            `json:"subject,omitempty" maxLength:"1000"`
	Text        string            `json:"text,omitempty"`
	HTML        string            `json:"html,omitempty"`
	Attachments []AttachmentInput `json:"attachments,omitempty"`
	InReplyTo   []string          `json:"inReplyTo,omitempty"`
	References  []string          `json:"references,omitempty"`
	// AccountID/Address are never used for routing. They exist only so a
	// client attempt to select an account is rejected instead of silently
	// ignored.
	AccountID string `json:"accountId,omitempty" doc:"不接受；账号由登录会话绑定"`
	Address   string `json:"address,omitempty" doc:"不接受；邮箱地址由服务端解析"`
}

// DraftRequest is POST /api/mail/webmail/drafts. Recipients are optional:
// a draft may be saved while the composer is still incomplete. When DraftID
// is set the old draft is replaced (JMAP message content is immutable, so the
// engine stores a new message and retires the previous one).
type DraftRequest struct {
	DraftID     string            `json:"draftId,omitempty" maxLength:"256" doc:"要替换的草稿 id；成功后删除"`
	IdentityID  string            `json:"identityId,omitempty"`
	To          []AddressInput    `json:"to,omitempty"`
	Cc          []AddressInput    `json:"cc,omitempty"`
	Bcc         []AddressInput    `json:"bcc,omitempty"`
	Subject     string            `json:"subject,omitempty" maxLength:"1000"`
	Text        string            `json:"text,omitempty"`
	HTML        string            `json:"html,omitempty"`
	Attachments []AttachmentInput `json:"attachments,omitempty"`
}

// DraftResult is the saved draft identity. savedAt is a server timestamp for
// the composer's "last saved" affordance.
type DraftResult struct {
	ID      string `json:"id"`
	SavedAt string `json:"savedAt"`
}

// Contact is one address-book card flattened for recipient completion.
type Contact struct {
	ID     string   `json:"id"`
	Name   string   `json:"name,omitempty"`
	Emails []string `json:"emails"`
}

// ContactList is GET /api/mail/webmail/contacts.
type ContactList struct {
	Items []Contact `json:"items"`
	State string    `json:"state,omitempty"`
}

// ContactInput is POST /api/mail/webmail/contacts.
type ContactInput struct {
	Name  string `json:"name,omitempty" maxLength:"200"`
	Email string `json:"email" maxLength:"320"`
}

// MailboxInput is POST /api/mail/webmail/mailboxes.
type MailboxInput struct {
	Name     string `json:"name" maxLength:"100"`
	ParentID string `json:"parentId,omitempty" maxLength:"256"`
}

// MailboxResult is the created/renamed custom mailbox.
type MailboxResult struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Role     string `json:"role,omitempty"`
	ParentID string `json:"parentId,omitempty"`
}

// EmailMailboxInput adds/removes custom label memberships on one email.
type EmailMailboxInput struct {
	Add    []string `json:"add,omitempty"`
	Remove []string `json:"remove,omitempty"`
}

// DeliveryStatus is one recipient's SMTP delivery result.
type DeliveryStatus struct {
	Delivered string `json:"delivered"`
	SMTPReply string `json:"smtpReply"`
	Displayed string `json:"displayed"`
}

// SendResult is the send endpoint payload. Sent=false with a readable
// SentError means the submission was accepted but the Sent copy could not be
// written; retrying the same request id only retries that final write.
type SendResult struct {
	EmailID        string                    `json:"emailId"`
	SubmissionID   string                    `json:"submissionId"`
	Sent           bool                      `json:"sent"`
	SentError      string                    `json:"sentError,omitempty"`
	Duplicate      bool                      `json:"duplicate"`
	UndoStatus     string                    `json:"undoStatus,omitempty"`
	DeliveryStatus map[string]DeliveryStatus `json:"deliveryStatus,omitempty"`
}

// UploadResult is POST /api/mail/webmail/attachments.
type UploadResult struct {
	BlobID string `json:"blobId"`
	Name   string `json:"name"`
	Type   string `json:"type"`
	Size   int64  `json:"size"`
}

// EventCatchup is the first SSE frame: either a full baseline or the changes
// since the states the browser last saw.
type EventCatchup struct {
	Event string
	Data  any
}

// BaselineEvent is emitted when the browser has no usable state cursor.
type BaselineEvent struct {
	MailboxState string        `json:"mailboxState"`
	EmailState   string        `json:"emailState"`
	Mailboxes    []MailboxInfo `json:"mailboxes"`
}

// ChangesEvent is emitted when a valid state cursor is supplied.
type ChangesEvent struct {
	EmailState   string   `json:"emailState"`
	MailboxState string   `json:"mailboxState"`
	Email        *Changes `json:"email,omitempty"`
	Mailbox      *Changes `json:"mailbox,omitempty"`
}

// Changes is the browser-safe JMAP /changes payload (account id stripped).
type Changes struct {
	OldState          string   `json:"oldState"`
	NewState          string   `json:"newState"`
	HasMoreChanges    bool     `json:"hasMoreChanges"`
	Created           []string `json:"created"`
	Updated           []string `json:"updated"`
	Destroyed         []string `json:"destroyed"`
	UpdatedProperties []string `json:"updatedProperties,omitempty"`
}

// StateEvent is a forwarded StateChange (account id stripped).
type StateEvent struct {
	Type    string            `json:"@type"`
	Changed map[string]string `json:"changed"`
}

// JMAPChanges is the standard JMAP /changes response body.
type JMAPChanges struct {
	AccountID         string   `json:"accountId"`
	OldState          string   `json:"oldState"`
	NewState          string   `json:"newState"`
	HasMoreChanges    bool     `json:"hasMoreChanges"`
	Created           []string `json:"created"`
	Updated           []string `json:"updated"`
	Destroyed         []string `json:"destroyed"`
	UpdatedProperties []string `json:"updatedProperties,omitempty"`
}

// ---------------------------------------------------------------------------
// Internal JMAP wire types.
// ---------------------------------------------------------------------------

type jmapMailbox struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	Role           string `json:"role"`
	ParentID       string `json:"parentId"`
	SortOrder      int    `json:"sortOrder"`
	TotalEmails    int64  `json:"totalEmails"`
	UnreadEmails   int64  `json:"unreadEmails"`
	TotalThreads   int64  `json:"totalThreads"`
	UnreadThreads  int64  `json:"unreadThreads"`
	MayReadItems   bool   `json:"mayReadItems"`
	MayAddItems    bool   `json:"mayAddItems"`
	MayRemoveItems bool   `json:"mayRemoveItems"`
	IsSubscribed   bool   `json:"isSubscribed"`
}

type jmapMailboxGet struct {
	AccountID string        `json:"accountId"`
	State     string        `json:"state"`
	List      []jmapMailbox `json:"list"`
	NotFound  []string      `json:"notFound"`
}

type jmapIdentity struct {
	ID            string         `json:"id"`
	Name          string         `json:"name"`
	Email         string         `json:"email"`
	ReplyTo       []EmailAddress `json:"replyTo"`
	Bcc           []EmailAddress `json:"bcc"`
	TextSignature string         `json:"textSignature"`
	HTMLSignature string         `json:"htmlSignature"`
	MayDelete     bool           `json:"mayDelete"`
}

type jmapIdentityGet struct {
	AccountID string         `json:"accountId"`
	State     string         `json:"state"`
	List      []jmapIdentity `json:"list"`
	NotFound  []string       `json:"notFound"`
}

type jmapQuota struct {
	ID           string `json:"id"`
	ResourceType string `json:"resourceType"`
	Used         int64  `json:"used"`
	HardLimit    int64  `json:"hardLimit"`
	SoftLimit    int64  `json:"softLimit"`
	Scope        string `json:"scope"`
}

type jmapQuotaGet struct {
	AccountID string      `json:"accountId"`
	List      []jmapQuota `json:"list"`
}

type jmapEmailBodyPart struct {
	PartID      string `json:"partId"`
	BlobID      string `json:"blobId"`
	Size        int64  `json:"size"`
	Name        string `json:"name"`
	Type        string `json:"type"`
	Charset     string `json:"charset"`
	Disposition string `json:"disposition"`
	CID         string `json:"cid"`
}

type jmapBodyValue struct {
	Value             string `json:"value"`
	IsEncodingProblem bool   `json:"isEncodingProblem"`
	IsTruncated       bool   `json:"isTruncated"`
}

type jmapEmail struct {
	ID            string                   `json:"id"`
	BlobID        string                   `json:"blobId"`
	ThreadID      string                   `json:"threadId"`
	MailboxIDs    map[string]bool          `json:"mailboxIds"`
	Keywords      map[string]bool          `json:"keywords"`
	Size          int64                    `json:"size"`
	ReceivedAt    string                   `json:"receivedAt"`
	SentAt        string                   `json:"sentAt"`
	Subject       string                   `json:"subject"`
	Preview       string                   `json:"preview"`
	HasAttachment bool                     `json:"hasAttachment"`
	From          []EmailAddress           `json:"from"`
	To            []EmailAddress           `json:"to"`
	Cc            []EmailAddress           `json:"cc"`
	Bcc           []EmailAddress           `json:"bcc"`
	ReplyTo       []EmailAddress           `json:"replyTo"`
	MessageID     []string                 `json:"messageId"`
	InReplyTo     []string                 `json:"inReplyTo"`
	References    []string                 `json:"references"`
	TextBody      []jmapEmailBodyPart      `json:"textBody"`
	HTMLBody      []jmapEmailBodyPart      `json:"htmlBody"`
	Attachments   []jmapEmailBodyPart      `json:"attachments"`
	BodyValues    map[string]jmapBodyValue `json:"bodyValues"`
}

type jmapEmailGet struct {
	AccountID string      `json:"accountId"`
	State     string      `json:"state"`
	List      []jmapEmail `json:"list"`
	NotFound  []string    `json:"notFound"`
}

type jmapEmailQuery struct {
	AccountID           string   `json:"accountId"`
	QueryState          string   `json:"queryState"`
	CanCalculateChanges bool     `json:"canCalculateChanges"`
	Position            int      `json:"position"`
	IDs                 []string `json:"ids"`
	Total               int      `json:"total"`
}

type jmapSetError struct {
	Type        string   `json:"type"`
	Description string   `json:"description"`
	Properties  []string `json:"properties"`
}

type jmapSetResponse struct {
	AccountID    string                     `json:"accountId"`
	OldState     string                     `json:"oldState"`
	NewState     string                     `json:"newState"`
	Created      map[string]json.RawMessage `json:"created"`
	NotCreated   map[string]jmapSetError    `json:"notCreated"`
	Updated      map[string]json.RawMessage `json:"updated"`
	NotUpdated   map[string]jmapSetError    `json:"notUpdated"`
	Destroyed    []string                   `json:"destroyed"`
	NotDestroyed map[string]jmapSetError    `json:"notDestroyed"`
}

type jmapSubmission struct {
	ID             string                        `json:"id"`
	EmailID        string                        `json:"emailId"`
	IdentityID     string                        `json:"identityId"`
	ThreadID       string                        `json:"threadId"`
	SendAt         string                        `json:"sendAt"`
	UndoStatus     string                        `json:"undoStatus"`
	DeliveryStatus map[string]jmapDeliveryStatus `json:"deliveryStatus"`
}

type jmapDeliveryStatus struct {
	Delivered string `json:"delivered"`
	SMTPReply string `json:"smtpReply"`
	Displayed string `json:"displayed"`
}

type jmapSubmissionGet struct {
	AccountID string           `json:"accountId"`
	State     string           `json:"state"`
	List      []jmapSubmission `json:"list"`
	NotFound  []string         `json:"notFound"`
}

type jmapThreadGet struct {
	AccountID string `json:"accountId"`
	State     string `json:"state"`
	List      []struct {
		ID       string   `json:"id"`
		EmailIDs []string `json:"emailIds"`
	} `json:"list"`
	NotFound []string `json:"notFound"`
}

// now is replaceable in tests.
var now = time.Now
