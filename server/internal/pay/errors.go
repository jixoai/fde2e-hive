// Package pay is the Hive PAY domain layer: channels, apps, orders, tail
// slots, channel ledger entries, reconciliation, webhook outbox, nonces and
// the single-instance scheduler. It talks raw pgx (no sqlc) and seals every
// secret with endpointcrypto.DerivePayKey (AES-256-GCM, row-bound AAD).
package pay

import (
	"errors"
	"fmt"
	"net/http"
	"time"
)

// Typed error codes returned by the domain layer; the control plane and the
// gateway map them to HTTP statuses.
const (
	CodeNotFound                 = "pay_not_found"
	CodeInvalid                  = "pay_invalid"
	CodeForbidden                = "pay_forbidden"
	CodeSecretForbidden          = "pay_secret_forbidden"
	CodeConflict                 = "pay_conflict"
	CodeIdempotencyConflict      = "pay_idempotency_conflict"
	CodeMerchantOrderNoConflict  = "pay_merchant_order_no_conflict"
	CodeSlotsExhausted           = "pay_slots_exhausted"
	CodeChannelUnavailable       = "pay_channel_unavailable"
	CodeChannelKindUnimplemented = "pay_channel_kind_unimplemented"
	CodeReconcileConflict        = "pay_reconcile_conflict"
	CodeWebhookTargetInvalid     = "pay_webhook_target_invalid"
	CodeEventRevoked             = "pay_event_revoked"
	CodeNotConfigured            = "pay_not_configured"
	CodeSitePaused               = "pay_site_paused"
	CodeWebhookDisabled          = "pay_webhook_disabled"
	CodeNonceReplayed            = "pay_nonce_replayed"
	CodeRateLimited              = "pay_rate_limited"
	CodeDeliveryAlreadySucceeded = "pay_delivery_already_succeeded"
	CodeInternal                 = "pay_internal"
)

// Error is the typed domain error. Status is the suggested HTTP status code,
// RetryAfter is set for rate/slot exhaustion style errors.
type Error struct {
	Code       string
	Status     int
	Message    string
	RetryAfter time.Duration
}

func (e *Error) Error() string {
	if e == nil {
		return "<nil>"
	}
	return fmt.Sprintf("pay:%s: %s", e.Code, e.Message)
}

// IsCode reports whether err (or any wrapped error) is a *Error with code.
func IsCode(err error, code string) bool {
	var target *Error
	if errors.As(err, &target) {
		return target.Code == code
	}
	return false
}

func newError(code string, status int, message string) *Error {
	return &Error{Code: code, Status: status, Message: message}
}

func errNotFound(what string) *Error {
	return newError(CodeNotFound, http.StatusNotFound, what+"未找到")
}

func errInvalid(message string) *Error {
	return newError(CodeInvalid, http.StatusUnprocessableEntity, message)
}

func errConflict(code, message string) *Error {
	if code == "" {
		code = CodeConflict
	}
	return newError(code, http.StatusConflict, message)
}

func errNotImplemented(message string) *Error {
	return newError(CodeChannelKindUnimplemented, http.StatusUnprocessableEntity, message)
}

func errInternal(message string) *Error {
	return newError(CodeInternal, http.StatusInternalServerError, message)
}

// RetryAfterSeconds returns the ceiling seconds for HTTP Retry-After.
func (e *Error) RetryAfterSeconds() int {
	if e == nil || e.RetryAfter <= 0 {
		return 0
	}
	secs := int((e.RetryAfter + time.Second - 1) / time.Second)
	if secs < 1 {
		secs = 1
	}
	return secs
}

// AsError extracts the typed *Error from err (nil, false when not a PAY
// domain error). The gateway and control plane use it to map codes/status.
func AsError(err error) (*Error, bool) {
	var target *Error
	if errors.As(err, &target) {
		return target, true
	}
	return nil, false
}
