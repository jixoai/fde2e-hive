// Package webmail implements the Hive Webmail BFF data plane: it resolves the
// signed-in Hive account to its control-plane mailbox and talks to Stalwart
// JMAP with a master-user token scoped to that mailbox.
//
// The BFF never accepts an accountId or mailbox address from the client: the
// target account always comes from the Hive control plane. The master-user
// username is assembled server-side and is never exposed to the browser.
package webmail

import (
	"errors"
	"fmt"
)

// Errors surfaced to the HTTP layer (mapped to E_WEBMAIL_* codes).
var (
	// ErrDisabled means the mail control plane (and therefore Webmail) is not
	// configured on this deployment.
	ErrDisabled = errors.New("webmail: disabled")
	// ErrNoMailbox means the account has no non-deleted mailbox.
	ErrNoMailbox = errors.New("webmail: account has no mailbox")
	// ErrMailboxPending means the mailbox has not finished provisioning.
	ErrMailboxPending = errors.New("webmail: mailbox is pending")
	// ErrMailboxSuspended means the mailbox is disabled.
	ErrMailboxSuspended = errors.New("webmail: mailbox is suspended")
	// ErrMailboxRoleMissing means a required system folder (Drafts/Sent) is
	// absent from the engine account.
	ErrMailboxRoleMissing = errors.New("webmail: required mailbox role is missing")
	// ErrForbidden means the account lacks the mail.basic capability.
	ErrForbidden = errors.New("webmail: mail capability missing")
	// ErrAccountInvalid means the control-plane address cannot be used safely
	// for master-user authentication (for example it contains '%').
	ErrAccountInvalid = errors.New("webmail: mailbox address is not safe for master authentication")
	// ErrNotFound is a missing email, mailbox or attachment on the engine.
	ErrNotFound = errors.New("webmail: not found")
	// ErrInvalid is a client-visible validation failure.
	ErrInvalid = errors.New("webmail: invalid request")
	// ErrTooLarge is a payload over the configured engine limit.
	ErrTooLarge = errors.New("webmail: content too large")
	// ErrRateLimited is an engine-side rate limit.
	ErrRateLimited = errors.New("webmail: mail engine rate limited")
	// ErrAuth means the master-user credentials were rejected or lack the
	// impersonation permission. It is surfaced as a readable E_WEBMAIL_AUTH
	// instead of a silent 500.
	ErrAuth = errors.New("webmail: mail engine authentication failed")
	// ErrUpstream is an engine transport, 5xx or protocol failure.
	ErrUpstream = errors.New("webmail: mail engine unavailable")
	// ErrSendFailed means EmailSubmission/set refused the message.
	ErrSendFailed = errors.New("webmail: submission failed")
	// ErrDraftFailed means Email/set refused to store or retire a draft.
	ErrDraftFailed = errors.New("webmail: draft save failed")
	// ErrDailySendLimit means the mailbox exhausted its daily outbound quota.
	ErrDailySendLimit = errors.New("webmail: daily send limit reached")
	// ErrCannotCalculateChanges tells the events layer to fall back to a
	// baseline snapshot because the client's state is no longer valid.
	ErrCannotCalculateChanges = errors.New("webmail: cannot calculate changes")
)

// ValidationError carries a field location and a user-readable sentence. It
// matches errors.Is(err, ErrInvalid).
type ValidationError struct {
	Field   string
	Message string
}

func (e *ValidationError) Error() string {
	if e.Field == "" {
		return e.Message
	}
	return e.Field + ": " + e.Message
}

// Is lets errors.Is(err, ErrInvalid) match every validation error.
func (e *ValidationError) Is(target error) bool { return target == ErrInvalid }

// Invalidf builds a ValidationError with a formatted message.
func Invalidf(field, format string, args ...any) error {
	return &ValidationError{Field: field, Message: fmt.Sprintf(format, args...)}
}
